import assert from "node:assert/strict";
import test from "node:test";
import { DatabaseSync } from "node:sqlite";
import { DeviceHub } from "../src/device-hub.ts";

const base = "https://hub.invalid";

function fixture(t) {
  const sockets = [];
  const db = new DatabaseSync(":memory:");
  t.after(() => db.close());
  const state = {
    storage: { sql: { exec: (sql, ...args) => db.prepare(sql).all(...args) } },
    getWebSockets: name => sockets.filter(s => !name || s.name === name),
    acceptWebSocket(ws, [name]) { ws.name = name; sockets.push(ws); },
  };
  // Node's Response cannot represent a Worker WebSocket upgrade.
  const NativeResponse = Response;
  t.mock.method(globalThis, "Response", class extends NativeResponse {
    constructor(body, init) {
      if (init?.status === 101) return init;
      super(body, init);
    }
  });
  globalThis.WebSocketPair = class {
    0 = {};
    1 = {
      readyState: WebSocket.OPEN, bufferedAmount: 0, messages: [],
      serializeAttachment(data) { this.data = structuredClone(data); },
      deserializeAttachment() { return structuredClone(this.data); },
      send(text) { this.messages.push(JSON.parse(text)); },
      close(code) { this.closed = code; this.readyState = WebSocket.CLOSED; },
    };
  };
  t.after(() => { delete globalThis.WebSocketPair; });

  let hub = new DeviceHub(state);
  function connect(name, headers = {}) {
    return hub.fetch(new Request(base + "/v2/device", { headers: {
      Upgrade: "websocket", "X-RA-Name": name, "X-RA-OS": "linux",
      "X-RA-Arch": "amd64", "X-RA-Version": "0.2.1", "X-RA-Control": "true", ...headers,
    } }));
  }
  function join(name, headers) {
    assert.equal(connect(name, headers).status, 101);
    return sockets.at(-1);
  }
  async function list() {
    return (await hub.fetch(new Request(base + "/devices")).json()).result.devices;
  }
  async function call(device, tool = "get_system", args = {}) {
    const request = new Request(base + "/call", {
      method: "POST", body: JSON.stringify({ device, tool, arguments: args }),
    });
    return (await hub.fetch(request)).json();
  }
  function reply(ws, frame) { hub.webSocketMessage(ws, JSON.stringify(frame)); }
  return { connect, join, list, call, reply, wake() { hub = new DeviceHub(state); }, get hub() { return hub; } };
}

const sent = () => new Promise(resolve => setImmediate(resolve));

test("temporary code expires across hibernation", async t => {
  const f = fixture(t);
  const issued = await f.hub.fetch(new Request(base + "/issue", {method: "POST"})).json();
  f.wake();
  t.mock.method(Date, "now", () => Date.parse(issued.result.expires_at));
  const response = f.hub.fetch(new Request(base + "/redeem", {method: "POST", headers: {
    Authorization: "Bearer " + issued.result.code, "X-RA-Device-Key": "a".repeat(64),
  }}));
  assert.equal(response.status, 401);
});

test("acknowledge a peer close when a hibernating socket is already closing", async t => {
  const f = fixture(t);
  const device = f.join("device");
  device.readyState = WebSocket.CLOSING;
  f.hub.webSocketClose(device);
  assert.equal(device.closed, 1000);
  const [offline] = await f.list();
  assert.equal(offline.status, "offline");
  assert.equal(offline.name, "device");
  assert.ok(Date.parse(offline.last_seen));
});

test("validate metadata and preserve named live sockets across hibernation", async t => {
  const f = fixture(t);
  for (const headers of [
    { Upgrade: "" }, { "X-RA-Name": "../x" }, { "X-RA-Name": "x".repeat(64) },
    { "X-RA-OS": "invalid" }, { "X-RA-Arch": " " }, { "X-RA-Version": "/x" },
    { "X-RA-Control": "yes" }, { "X-RA-Control": "false" }, { "X-RA-Control": "" },
  ]) assert.equal(f.connect("test", headers).status, 400);
  assert.deepEqual(await f.list(), []);
  const b = f.join("b", { "X-RA-OS": "windows", "X-RA-Control": "true" });
  const a = f.join("a");
  assert.equal(f.connect("b").status, 409);
  f.wake();
  assert.deepEqual((await f.list()).map(({last_seen, ...row}) => row), [
    { name: "a", os: "linux", arch: "amd64", control: true, agent_version: "0.2.1", status: "online" },
    { name: "b", os: "windows", arch: "amd64", control: true, agent_version: "0.2.1", status: "online" },
  ]);
  b.readyState = WebSocket.CLOSING;
  f.hub.webSocketClose(b);
  f.wake();
  assert.deepEqual((await f.list()).map(d => d.status), ["online", "offline"]);
  assert.equal((await f.call("b")).error.code, "unreachable");
  // A hibernated socket without an explicit grant must reconnect.
  a.data.control = false;
  for (const tool of ["get_system", "run_command", "stop_task", "write_file", "read_file", "list_files", "manage_file", "take_screenshot"]) {
    assert.equal((await f.call("a", tool)).error.code, "access_denied");
  }
  assert.equal(a.messages.length, 0);
  a.data.control = true;
  const pending = f.call("a");
  await sent();
  f.reply(a, { id: a.messages[0].id, result: { cpu: 20 } });
  assert.deepEqual((await pending).result, { cpu: 20 });
});

test("correlate concurrent out-of-order responses and ignore spoofed and duplicate IDs", async t => {
  const f = fixture(t);
  const a = f.join("a"), b = f.join("b");
  const first = f.call("a"), second = f.call("a", "read_task_output", { offset: 5 });
  const third = f.call("b", "get_hardware");
  await sent();
  const [x, y] = a.messages;
  assert.match(x.id, /^[a-f0-9]{32}$/);
  assert.notEqual(x.id, y.id);
  assert.deepEqual(y, { id: y.id, tool: "read_task_output", arguments: { offset: 5 } });
  f.reply(b, { id: x.id, result: "wrong device" });
  f.reply(a, { id: y.id, error: { code: "not_found", message: "missing" } });
  f.reply(a, { id: y.id, result: "late" });
  f.reply(b, { id: b.messages[0].id, result: 3 });
  f.reply(a, { id: x.id, result: 1 });
  assert.equal((await first).result, 1);
  assert.deepEqual((await second).error, { code: "not_found", message: "missing" });
  assert.equal((await third).result, 3);
});

test("lost task acknowledgements are uncertain, never retried, even across reconnects", async t => {
  const f = fixture(t);
  const a = f.join("a", { "X-RA-Control": "true" });
  const run = f.call("a", "run_command"), read = f.call("a");
  await sent();
  f.hub.webSocketClose(a);
  const replacement = f.join("a", { "X-RA-Control": "true" });
  const result = await run;
  assert.equal(result.error.code, "result_unknown");
  assert.match(result.error.message, /get_task_status/);
  assert.equal((await read).error.code, "unreachable");
  assert.equal(a.messages.length, 2);
  assert.equal(replacement.messages.length, 0);
  replacement.send = () => { throw new Error("network"); };
  assert.equal((await f.call("a", "run_command")).error.code, "result_unknown");
  assert.equal(replacement.closed, 1011);
});

test("a deadline releases pending calls without closing a usable socket", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  const ws = f.join("device", { "X-RA-Control": "true" });
  const read = f.call("device"), run = f.call("device", "run_command");
  await sent();
  t.mock.timers.tick(25_000);
  assert.equal((await read).error.code, "timeout");
  assert.equal((await run).error.code, "result_unknown");
  assert.equal(ws.messages.length, 2);
  const fresh = f.call("device");
  await sent();
  f.reply(ws, { id: ws.messages[0].id, result: "late" });
  f.reply(ws, { id: ws.messages[2].id, result: "fresh" });
  assert.equal((await fresh).result, "fresh");
});

test("bound queue and UTF-8 frame sizes, reject malformed replies", async t => {
  const f = fixture(t);
  const ws = f.join("a");
  assert.equal((await f.call("a", "shell")).error.code, "invalid_argument");
  assert.equal((await f.call("a", "get_disk", [])).error.code, "invalid_argument");
  assert.equal((await f.call("a", "get_disk", { x: "盘".repeat(50_000) })).error.code, "invalid_argument");
  ws.bufferedAmount = 131073;
  assert.equal((await f.call("a")).error.code, "busy");
  assert.equal(ws.messages.length, 0);
  for (const [message, code] of [[new ArrayBuffer(1), 1003], ["盘".repeat(50_000), 1009], ["{", 1007], ["{}", 1008]]) {
    const device = f.join("b");
    const call = f.call("b");
    await sent();
    f.hub.webSocketMessage(device, message);
    assert.equal(device.closed, code);
    assert.equal((await call).error.code, "unreachable");
  }
  const device = f.join("b");
  const batch = Array.from({ length: 64 }, () => f.call("b"));
  await sent();
  assert.equal((await f.call("b")).error.code, "busy");
  f.hub.webSocketError(device);
  assert.ok((await Promise.all(batch)).every(r => r.error.code === "unreachable"));
});

test("late close never overrides a replacement and writes are uncertain on disconnect", async t => {
  const f = fixture(t);
  const old = f.join("box");
  old.readyState = WebSocket.CLOSING;
  const current = f.join("box", { "X-RA-Version": "2.0", "X-RA-Control": "true", "X-RA-Platform": "ubuntu 24.04" });
  f.hub.webSocketClose(old);
  const [device] = await f.list();
  assert.equal(device.agent_version, "2.0");
  assert.equal(device.platform, "ubuntu 24.04");
  assert.equal(device.status, "online");
  const call = f.call("box", "write_file");
  await sent();
  f.hub.webSocketClose(current);
  assert.equal((await call).error.code, "result_unknown");
  f.wake();
  assert.equal((await f.list())[0].status, "offline");
});
