// Only proxy official release files. Never forward the caller's headers or URL.
const assets = new Map([
  ["/dl/RemoteAgent.exe", "RemoteAgent.exe"],
  ["/dl/remoteagent", "remoteagent"],
]);
const releases = "https://github.com/1222hxy/remoteagent/releases/";
const latest = releases + "latest/download/update.json";
const updateFile = /^remoteagent-(\d{1,9}\.\d{1,9}\.\d{1,9})-(?:windows|linux)-amd64\.zip$/;

// Pin every download to the version in its filename, even if Latest changes
// between checking and installing. Never forward an arbitrary URL or path.
function updateSource(path: string) {
  if (path === "/dl/updates/latest") return { url: latest };
  if (!path.startsWith("/dl/updates/")) return;
  const file = path.slice("/dl/updates/".length);
  const match = updateFile.exec(file);
  if (match) return { file, url: releases + "download/v" + match[1] + "/" + file };
}

function manifest(data: unknown) {
  if (!data || typeof data !== "object") return;
  const r = data as Record<string, unknown>;
  if (r.draft !== false || r.prerelease !== false || !Array.isArray(r.assets)) return;
  const files = [];
  for (const a of r.assets) {
    if (typeof a?.name !== "string") continue;
    const match = updateFile.exec(a.name);
    if (!match || "v" + match[1] !== r.tag_name) continue;
    if (!Number.isSafeInteger(a.size) || a.size <= 0 || a.size > 96*1024*1024 ||
        typeof a.digest !== "string" || !/^sha256:[0-9a-f]{64}$/.test(a.digest)) return;
    const bin = a.binary;
    const binary = bin && Number.isSafeInteger(bin.offset) && bin.offset > 0 &&
      Number.isSafeInteger(bin.compressed) && bin.compressed > 0 && bin.offset + bin.compressed <= a.size &&
      Number.isSafeInteger(bin.size) && bin.size > 0 && bin.size <= 96*1024*1024 &&
      typeof bin.digest === "string" && /^sha256:[0-9a-f]{64}$/.test(bin.digest)
      ? { offset: bin.offset, compressed: bin.compressed, size: bin.size, digest: bin.digest } : undefined;
    files.push({ name: a.name, size: a.size, digest: a.digest, binary });
  }
  if (files.length) return {
    tag_name: r.tag_name, draft: false, prerelease: false, assets: files,
    body: typeof r.body === "string" ? r.body.slice(0, 65536) : "",
    body_en: typeof r.body_en === "string" ? r.body_en.slice(0, 65536) : "",
  };
}

function error(status: number): Response {
  return new Response(null, { status, headers: { "Cache-Control": "no-store" } });
}

export default {
  async fetch(request, _env, ctx): Promise<Response> {
    const url = new URL(request.url);
    const update = updateSource(url.pathname);
    const file = update?.file ?? assets.get(url.pathname);
    if ((!file && !update) || url.search || url.protocol !== "https:") return error(404);
    if (request.method !== "GET" && request.method !== "HEAD") {
      return new Response(null, { status: 405, headers: { Allow: "GET, HEAD" } });
    }

    // Never reuse a stale "latest" response after changing the release layout.
    const range = file && request.method === "GET" ? request.headers.get("Range") : null;
    if (range && !/^bytes=(?:\d{1,16}-\d{0,16}|-\d{1,16})$/.test(range)) return error(416);
    const validator = range && request.headers.get("If-Range");
    const key = new Request(url.origin + (file ? "/single-file" : "/manifest-v2") + url.pathname,
      range ? {headers: {Range: range}} : {});
    const cache = caches.default;
    const hit = await cache.match(key);
    if (hit && (!validator || validator === hit.headers.get("ETag")) &&
        (!range || hit.status === 206 || hit.status === 416)) {
      return request.method === "HEAD" ? new Response(null,hit) : hit;
    }

    // Cache fixed-size segments for immutable release archives only. The
    // Cache API stores 200 responses, so restore 206 on the way out.
    const block = 512 * 1024;
    const match = update?.file && !validator && range?.match(/^bytes=(\d+)-(\d+)$/);
    const start = Number(match?.[1]), end = Number(match?.[2]);
    const partKey = match && start % block === 0 && start < 96*1024*1024 &&
      end >= start && end < start + block ? new Request(key.url + "/part/" + start + "-" + end) : null;
    if (partKey) {
      const part = await cache.match(partKey);
      if (part) return new Response(part.body, {status:206, headers:part.headers});
    }

    // GitHub redirects to a signed release asset. Resolve it at the edge.
    const upstream = new Headers({"User-Agent":"RemoteAgent-Downloads", "Accept-Encoding":"identity"});
    if (range) upstream.set("Range",range);
    if (validator && /^"[^"\r\n]{1,160}"$/.test(validator)) upstream.set("If-Range",validator);
    else if (validator) upstream.delete("Range");
    const asset = await fetch(update?.url ?? releases + "latest/download/" + file, {
      method: file ? request.method : "GET",
      redirect: "follow",
      headers: upstream,
    }).catch(() => null);
    if (range && asset?.status === 416) return error(416);
    const partial = range && asset?.status === 206;
    if (!asset || (!partial && asset.status !== 200) || (file && asset.headers.get("Content-Type")?.startsWith("text/"))) {
      return error(502);
    }
    if (!file) {
      const info = manifest(await asset.json().catch(() => null));
      if (!info) return error(502);
      const response = Response.json(info, { headers: { "Cache-Control": "public, max-age=60" } });
      ctx.waitUntil(cache.put(key, response.clone()));
      return request.method === "HEAD" ? new Response(null, response) : response;
    }

    const headers = new Headers({
      "Content-Type": "application/octet-stream",
      "Accept-Ranges": "bytes",
      "Content-Disposition": `attachment; filename="${file}"`,
      "X-Content-Type-Options": "nosniff",
      "Cache-Control": update ? "public, max-age=86400" : "public, max-age=300",
    });
    const size = asset.headers.get("Content-Length");
    if (size) headers.set("Content-Length", size);
    const etag = asset.headers.get("ETag");
    if (etag) headers.set("ETag",etag);
    if (partial) {
      const contentRange = asset.headers.get("Content-Range");
      if (!contentRange || !/^bytes \d+-\d+\/\d+$/.test(contentRange)) return error(502);
      headers.set("Content-Range",contentRange);
      if (partKey && contentRange.startsWith("bytes "+start+"-"+end+"/") &&
          Number(size) === end-start+1 && (end-start+1 === block || contentRange.endsWith("/"+(end+1)))) {
        const chunk = await asset.arrayBuffer();
        if (chunk.byteLength !== end-start+1) return error(502);
        ctx.waitUntil(cache.put(partKey, new Response(chunk, {headers})));
        return new Response(chunk, {status:206, headers});
      }
    }
    const response = new Response(asset.body, { headers, status: asset.status });
    if (request.method === "GET" && !range) ctx.waitUntil(cache.put(key, response.clone()));
    return response;
  },
} satisfies ExportedHandler;
