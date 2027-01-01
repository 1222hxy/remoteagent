import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import test from "node:test";
import { runInNewContext } from "node:vm";
import { deflateRawSync } from "node:zlib";
import { downloadScript } from "../src/download.ts";

const digest = data => "sha256:" + createHash("sha256").update(data).digest("hex");
const app = Buffer.from("verified executable");
const compressed = deflateRawSync(app);
const block = 512 * 1024;
const archive = Buffer.concat([Buffer.from("header"), compressed, Buffer.alloc(3 * block, 17)]);
const asset = {
  name: "remoteagent-0.2.7-windows-amd64.zip", digest: digest(archive), size: archive.length,
  binary: { offset: 6, compressed: compressed.length, size: app.length, digest: digest(app) },
};

// Exercise the exact script shipped by the landing page. Stub only the DOM,
// network and object URL lifetime. Hashing and decompression run for real.
function browser(respond, file = asset) {
  const requests = [], saved = [];
  const button = () => ({ addEventListener(name, fn) { this[name] = fn; } });
  const link = { ...button(), download: "RemoteAgent.exe", href: "/dl/RemoteAgent.exe" };
  const elements = { button: button(), a: button(), progress: {}, "#transfer-state": {}, "#version": {} };
  elements["#transfer"] = { querySelector: key => elements[key] };
  const document = {
    querySelector: key => elements[key], querySelectorAll: () => [link],
    createElement: () => ({ click() { saved.push(this.href); }, remove() {} }),
    body: { append() {} },
  };
  const fetch = async (url, options) => {
    if (url === "/dl/updates/latest") return Response.json({ tag_name: "v0.2.7", assets: [file] });
    assert.equal(url, "/dl/updates/" + file.name);
    const match = /^bytes=(\d+)-(\d+)$/.exec(options.headers?.Range);
    const request = { start: match && Number(match[1]), end: match && Number(match[2]), signal: options.signal };
    requests.push(request);
    return respond(request, requests);
  };
  runInNewContext(downloadScript, {
    document, fetch, window: { DecompressionStream, crypto }, crypto, DecompressionStream,
    AbortSignal, AbortController, performance, Blob, URL: { createObjectURL: blob => blob },
    setTimeout: (fn, ms) => ms === 60000 ? undefined : setTimeout(fn, ms), clearTimeout,
  });
  return { requests, saved, status: elements["#transfer-state"], cancel: elements.button.click,
    start: () => link.click({ preventDefault() {} }) };
}

function segment({ start, end }, body = archive.subarray(start, end + 1)) {
  return new Response(body, { status: 206, headers: {
    "Content-Range": "bytes " + start + "-" + end + "/" + archive.length,
  } });
}

test("an ignored Range reuses one full response and verifies both digests", async () => {
  const page = browser(() => new Response(archive));
  await page.start();
  assert.equal(page.requests.length, 1);
  assert.equal(page.saved.length, 1);
  assert.deepEqual(Buffer.from(await page.saved[0].arrayBuffer()), app);
  for (const file of [{ ...asset, digest: digest(app) },
    { ...asset, binary: { ...asset.binary, digest: digest(archive) } }]) {
    const bad = browser(() => new Response(archive), file);
    await bad.start();
    assert.equal(bad.requests.length, 1);
    assert.equal(bad.saved.length, 0);
    assert.match(bad.status.textContent, /校验失败/);
  }
});

test("a rejected range falls back once without a Range header", async () => {
  const page = browser(req => req.start === null ? new Response(archive) : new Response(null, {status:416}));
  await page.start();
  assert.deepEqual(page.requests.map(r => r.start), [0,null]);
  assert.equal(page.saved.length, 1);
});

test("parallel segments resume only missing bytes after short reads", async () => {
  const page = browser(req => req.start === 0 ? segment(req, archive.subarray(0, 123)) : segment(req));
  await page.start();
  assert.deepEqual(page.requests.map(r => r.start).sort((a,b) => a-b), [0,123,block,2*block,3*block]);
  assert.equal(page.saved.length, 1);
});

test("loss of range support stops other writers and saves only the verified whole file", async () => {
  const page = browser(req => {
    if (!req.start) return segment(req);
    if (req.start === block) return new Response(archive);
    return new Promise((_, reject) => req.signal.addEventListener("abort", () => reject(req.signal.reason)));
  });
  await page.start();
  assert.ok(page.requests.some(r => r.start > block && r.signal.aborted));
  assert.equal(page.saved.length, 1);
  assert.deepEqual(Buffer.from(await page.saved[0].arrayBuffer()), app);
});

test("cancel during full response never saves a file", async () => {
  const page = browser(({signal}) => new Response(new ReadableStream({
    start(controller) {
      signal.addEventListener("abort", () => controller.error(signal.reason));
      queueMicrotask(page.cancel);
    },
  })));
  await page.start();
  assert.equal(page.requests.length, 1);
  assert.equal(page.saved.length, 0);
  assert.match(page.status.textContent, /取消/);
});
