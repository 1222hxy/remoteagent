import assert from "node:assert/strict";
import { timingSafeEqual } from "node:crypto";
import test from "node:test";
import worker from "../src/index.ts";

// Node's Web Crypto lacks this Workers extension. All network calls are mocked.
crypto.subtle.timingSafeEqual = timingSafeEqual;
const env = {
  ACCESS_TOKEN: "a".repeat(32),
  ORIGIN_TOKEN: "b".repeat(32),
  ORIGIN_URL: "https://origin.invalid:8443",
};
function request(path = "/v1/ws", headers = {}, method = "GET") {
  return new Request("https://edge.invalid" + path, {
    method,
    headers: { Upgrade: "websocket", Authorization: `Bearer ${env.ACCESS_TOKEN}`, ...headers },
  });
}

test("reject invalid requests or configuration before fetching", async (t) => {
  const upstream = t.mock.method(globalThis, "fetch", async () => new Response());
  for (const [req, status] of [
    [request("/other"), 404],
    [request("/v1/ws?target=https://other.invalid"), 400],
    [request("/v1/ws", {}, "POST"), 405],
    [request("/v1/ws", { Upgrade: "h2c" }), 426],
    [request("/v1/ws", { Authorization: "" }), 401],
    [request("/v1/ws", { Authorization: `Bearer ${env.ORIGIN_TOKEN}` }), 401],
  ]) {
    assert.equal((await worker.fetch(req, env)).status, status);
  }
  for (const override of [
    { ACCESS_TOKEN: "short" }, { ORIGIN_TOKEN: "short" }, { ORIGIN_TOKEN: env.ACCESS_TOKEN },
    ...["http://example.invalid", "https://user@example.invalid", "https://example.invalid/..",
        "https://example.invalid?", "https://example.invalid#", "https://example.invalid:65536"]
      .map(ORIGIN_URL => ({ ORIGIN_URL })),
  ]) {
    assert.equal((await worker.fetch(request(), { ...env, ...override })).status, 503);
  }
  assert.equal(upstream.mock.callCount(), 0);
});

test("use a fixed origin, replace authorization and allowlist handshake headers", async (t) => {
  const socket = {};
  const upstream = t.mock.method(globalThis, "fetch", async () => ({
    status: 101,
    webSocket: socket,
    headers: new Headers({ "Sec-WebSocket-Protocol": "v1", "Set-Cookie": "unused" }),
  }));
  // Standard Node Response does not implement Workers' 101/WebSocket response.
  t.mock.method(globalThis, "Response", class {
    constructor(_body, init) { return init; }
  });
  const response = await worker.fetch(request("/v1/ws", {
    "Sec-WebSocket-Protocol": "v1", "Sec-WebSocket-Version": "13",
    Cookie: "unused", "X-Target": "https://other.invalid", Connection: "Upgrade, x-target",
  }), env);
  const [url, init] = upstream.mock.calls[0].arguments;
  assert.equal(url, env.ORIGIN_URL + "/v1/ws");
  assert.equal(init.method, "GET");
  assert.equal(init.redirect, "manual");
  assert.deepEqual(Object.fromEntries(init.headers), {
    authorization: `Bearer ${env.ORIGIN_TOKEN}`, connection: "Upgrade", upgrade: "websocket",
    "sec-websocket-protocol": "v1", "sec-websocket-version": "13",
  });
  assert.equal(response.status, 101);
  assert.equal(response.webSocket, socket);
  assert.equal(response.headers.get("Sec-WebSocket-Protocol"), "v1");
  assert.equal(response.headers.has("Set-Cookie"), false);
});

test("do not relay upstream redirects or error details", async (t) => {
  const upstream = t.mock.method(globalThis, "fetch", async () =>
    new Response("private", { status: 302, headers: { Location: "https://other.invalid" } }));
  const response = await worker.fetch(request(), env);
  assert.equal(upstream.mock.callCount(), 1);
  assert.equal(response.status, 502);
  assert.equal(response.headers.has("Location"), false);
  assert.equal(await response.text(), "");
});
