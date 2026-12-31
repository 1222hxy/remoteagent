import assert from "node:assert/strict";
import { timingSafeEqual } from "node:crypto";
import test from "node:test";
import worker, { AssistancePair } from "../src/index.ts";

crypto.subtle.timingSafeEqual = timingSafeEqual;
const tokens = { HOST_TOKEN: "h".repeat(32), ACCESS_TOKEN: "a".repeat(32) };
const pair = "ab".repeat(32);

function request(role, headers = {}, path = "/v2/ws") {
  const token = role === "host" ? tokens.HOST_TOKEN : tokens.ACCESS_TOKEN;
  return new Request("https://edge.invalid" + path, { headers: {
    Authorization: `Bearer ${token}`, Upgrade: "websocket",
    "X-RA-Role": role, "X-RA-Pair": pair, ...headers,
  } });
}

test("reject invalid handshakes and credentials before opening an object", async (t) => {
  const getByName = t.mock.fn();
  const env = { ...tokens, PAIRS: { getByName } };
  for (const [req, status] of [
    [request("host", {}, "/other"), 404],
    [request("host", {}, "/v2/ws?target=other"), 400],
    [request("host", { Upgrade: "h2c" }), 426],
    [request("unknown"), 400],
    [request("host", { "X-RA-Pair": pair.toUpperCase() }), 400],
    [request("controller", { Authorization: `Bearer ${tokens.HOST_TOKEN}` }), 401],
    [request("host", { Authorization: `Bearer ${tokens.ACCESS_TOKEN}` }), 401],
  ]) assert.equal((await worker.fetch(req, env)).status, status);
  for (const secret of ["short", tokens.HOST_TOKEN]) {
    assert.equal((await worker.fetch(request("host"), { ...env, ACCESS_TOKEN: secret })).status, 503);
  }
  assert.equal(getByName.mock.callCount(), 0);
});

test("MCP is opt-in, isolates device credentials and keeps internal routes private", async t => {
  const token = "m".repeat(32);
  const fetch = t.mock.fn(() => new Response(null, { status: 409 }));
  const getByName = t.mock.fn(() => ({ fetch }));
  const env = { ...tokens, ACCESS_TEAM: "demo", ACCESS_AUD: "test", MCP_HOST_TOKEN: token, DEVICES: { getByName } };
  const req = request("host", {
    "X-RA-Name": "box", "Authorization": "Bearer " + token, Cookie: "private",
  }, "/v2/device");
  for (const path of ["/call", "/devices", "/mcp/ws"]) {
    assert.equal((await worker.fetch(request("host", {}, path), env)).status, 404);
  }
  for (const config of [tokens, { ...env, ACCESS_TEAM: "" }, { ...env, MCP_HOST_TOKEN: tokens.HOST_TOKEN }]) {
    assert.equal((await worker.fetch(req, config)).status, 503);
    assert.equal((await worker.fetch(new Request("https://edge.invalid/mcp"), config)).status, 503);
  }
  assert.equal(getByName.mock.callCount(), 0);
  assert.equal((await worker.fetch(req, env)).status, 409);
  assert.deepEqual(getByName.mock.calls[0].arguments, ["personal"]);
  assert.deepEqual(Object.fromEntries(fetch.mock.calls[0].arguments[1].headers),
                   { upgrade: "websocket", "x-ra-name": "box" });
});

test("pass only the verified role to the named object", async (t) => {
  const fetch = t.mock.fn(() => new Response(null, { status: 503 }));
  const getByName = t.mock.fn(() => ({ fetch }));
  const req = request("controller", { Cookie: "unused", "X-Target": "unused" });
  const res = await worker.fetch(req, { ...tokens, PAIRS: { getByName } });
  assert.equal(res.status, 503);
  assert.deepEqual(getByName.mock.calls[0].arguments, [pair]);
  assert.deepEqual(fetch.mock.calls[0].arguments[1].headers, {
    Upgrade: "websocket", "X-RA-Role": "controller",
  });
});

test("restore pairings from socket state and close only the affected link", (t) => {
  const sockets = [];
  const state = {
    getWebSockets: tag => sockets.filter(s => !tag || s.tags.includes(tag)),
    acceptWebSocket(ws, tags) { ws.tags = tags; sockets.push(ws); },
  };
  // Node lacks the Workers WebSocketPair and HTTP 101 response extensions.
  globalThis.WebSocketPair = class {
    0 = {};
    1 = {
      readyState: WebSocket.OPEN, bufferedAmount: 0, messages: [],
      serializeAttachment(value) { this.data = structuredClone(value); },
      deserializeAttachment() { return this.data; },
      send(data) { this.messages.push(data); },
      close(code) { this.readyState = WebSocket.CLOSED; this.code = code; },
    };
  };
  t.after(() => { delete globalThis.WebSocketPair; });
  t.mock.method(globalThis, "Response", class { constructor(_, init) { return init; } });
  const open = role => new AssistancePair(state).fetch(request(role)).status;
  assert.equal(open("controller"), 503);
  for (let i = 0; i < 2; i++) {
    assert.equal(open("host"), 101);
    assert.equal(open("controller"), 101);
    assert.equal(open("controller"), 503);
  }
  const [h1, c1, h2, c2] = sockets;
  const obj = new AssistancePair(state);
  const frame = new ArrayBuffer(65536);
  obj.webSocketMessage(c1, frame);
  assert.deepEqual(h1.messages, ["ready", frame]);
  assert.deepEqual(h2.messages, ["ready"]);
  obj.webSocketMessage(h1, new ArrayBuffer(65537));
  assert.equal(c1.code, 1009);
  assert.equal(h1.code, 1009);
  assert.equal(c2.readyState, WebSocket.OPEN);
  obj.webSocketClose(c2);
  assert.equal(h2.code, 1000);
});
