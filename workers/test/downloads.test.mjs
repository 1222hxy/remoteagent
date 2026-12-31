import assert from "node:assert/strict";
import test from "node:test";
import proxy from "../downloads/index.ts";

test("updates stay on the download domain and only proxy matching release files", async t => {
  const name = "remoteagent-0.2.3-windows-amd64.zip";
  const file = {name, size: 321, digest: "sha256:" + "a".repeat(64)};
  file.binary = {offset: 50, compressed: 171, size: 412, digest: "sha256:"+"b".repeat(64)};
  const release = {tag_name: "v0.2.3", draft: false, prerelease: false, body: "更新", body_en: "Changes",
    assets: [{...file, browser_download_url: "https://invalid.example/"}, {...file, name: "other.zip"}]};
  const hits = new Map();
  globalThis.caches = {default: {match: key => hits.get(key.url)?.clone(), put: (key, res) => hits.set(key.url, res)}};
  const upstream = [];
  t.mock.method(globalThis, "fetch", async (url, options) => {
    upstream.push(url);
    assert.equal(options.redirect, "follow");
    assert.equal(new Headers(options.headers).has("authorization"), false);
    if (new Headers(options.headers).get("range") === "bytes=1-2") {
      return new Response(new Uint8Array([2,3]), {status:206,headers:{"Content-Range":"bytes 1-2/3"}});
    }
    if (new Headers(options.headers).get("range") === "bytes=0-2") {
      return new Response(new Uint8Array([1,2,3]), {status:206,headers:{"Content-Range":"bytes 0-2/3","Content-Length":"3"}});
    }
    if (url.endsWith("/latest/download/update.json")) return Response.json(release);
    return new Response(new Uint8Array([1,2,3]));
  });
  const request = (path, method = "GET") => proxy.fetch(new Request("https://ra.cocoseek.xyz/dl/" + path,
    {method, headers: {authorization:"ignored"}}), {}, {waitUntil() {}});
  for (const path of ["updates/foo", "updates/x/"+name, "updates/"+name+"?url=x", "updates/"+name+".exe"]) {
    assert.equal((await request(path)).status, 404);
  }
  assert.equal((await request("updates/latest","POST")).status, 405);
  assert.equal(upstream.length, 0);
  const part = () => proxy.fetch(new Request("https://ra.cocoseek.xyz/dl/RemoteAgent.exe",
    {headers:{Range:"bytes=1-2"}}), {}, {waitUntil(){}});
  const segment = await part();
  assert.equal(segment.status,206);
  assert.equal(segment.headers.get("Content-Range"),"bytes 1-2/3");
  assert.deepEqual([...new Uint8Array(await segment.arrayBuffer())],[2,3]);
  assert.equal(hits.size,0);
  upstream.length=0;
  const info = await request("updates/latest");
  assert.deepEqual(await info.json(), {...release, assets: [file]});
  assert.equal((await request("updates/latest", "HEAD")).body, null);
  assert.equal(upstream.length, 1);
  const block = () => proxy.fetch(new Request("https://ra.cocoseek.xyz/dl/updates/"+name,
    {headers:{Range:"bytes=0-2"}}), {}, {waitUntil(){}});
  assert.equal((await block()).status,206);
  const cached=await block();
  assert.equal(cached.status,206);
  assert.equal(cached.headers.get("Content-Range"),"bytes 0-2/3");
  assert.deepEqual([...new Uint8Array(await cached.arrayBuffer())],[1,2,3]);
  assert.equal(upstream.length,2);
  const result = await request("updates/"+name);
  assert.equal(result.status, 200);
  assert.equal(result.headers.get("location"), null);
  assert.equal(upstream.at(-1), "https://github.com/1222hxy/remoteagent/releases/download/v0.2.3/"+name);
  for(const name of ["RemoteAgent.exe", "remoteagent"]) {
    const binary=await request(name);
    assert.equal(binary.status,200);
    assert.equal(binary.headers.get("Content-Disposition"), 'attachment; filename="'+name+'"');
    assert.equal(upstream.at(-1), "https://github.com/1222hxy/remoteagent/releases/latest/download/"+name);
    assert.equal((await request(name,"HEAD")).body,null);
  }
  for(const old of ["ps","sh","win","linux","win.zip","updates/remoteagent-cli-0.2.3-windows-amd64.zip"]) {
    assert.equal((await request(old)).status,404);
  }
  hits.clear();
  release.prerelease = true;
  assert.equal((await request("updates/latest")).status, 502);
  release.prerelease = false;
  release.assets[0].digest = "bad";
  assert.equal((await request("updates/latest")).status, 502);
});
