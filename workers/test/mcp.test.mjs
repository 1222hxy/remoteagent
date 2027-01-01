import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { once } from "node:events";
import { mkdtemp, rm, readFile } from "node:fs/promises";
import { hostname, tmpdir } from "node:os";
import { isAbsolute, join } from "node:path";
import { after, before, test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { Client, StreamableHTTPClientTransport } from "@modelcontextprotocol/client";
import { build } from "esbuild";
import { exportJWK, generateKeyPair, SignJWT } from "jose";
import { convertV4MiniflareOptions, Miniflare, Response as MFResponse } from "miniflare";

import { checkDesktop } from "./pairing.test.mjs";
const audience = "remoteagent-local-test";
const issuer = "https://demo.cloudflareaccess.com";
const deviceToken = "d".repeat(32);
const host = process.env.RA_MCP_TEST_HOST;
const client = new Client({ name: "remoteagent-test", version: "1" });
let mf, url, sign;

before(async () => {
  const { publicKey, privateKey } = await generateKeyPair("RS256");
  const key = { ...await exportJWK(publicKey), kid: "test", alg: "RS256" };
  sign = (aud, expires = "5m") => new SignJWT({ sub: "local-user" }).setProtectedHeader({ alg: key.alg, kid: key.kid })
    .setIssuer(issuer).setAudience(aud).setIssuedAt().setExpirationTime(expires).sign(privateKey);

  // Model TLS termination on loopback only. All public routes, Access checks
  // and Durable Objects are the real Worker. No deployment settings are read.
  const bundle = await build({
    stdin: { resolveDir: import.meta.dirname, contents: `
      import worker from "../src/index.ts";
      export { DeviceHub, AssistancePair } from "../src/index.ts";
      export default { fetch(request, env, ctx) {
        const uri = new URL(request.url);
        if (uri.hostname === "127.0.0.1" && uri.protocol === "http:") {
          uri.protocol = "https:";
          request = new Request(uri, request);
        }
        return worker.fetch(request, env, ctx);
      } };
    ` },
    bundle: true, write: false, format: "esm", conditions: ["workerd", "worker"],
    external: ["cloudflare:*", "node:*"],
  });
  mf = new Miniflare(convertV4MiniflareOptions({
    host: "127.0.0.1", workers: [{
      name: "mcp-test", modules: true, script: bundle.outputFiles[0].text,
      compatibilityDate: "2026-12-01", compatibilityFlags: ["nodejs_compat"],
      bindings: {
        ACCESS_TEAM: "demo", ACCESS_AUD: audience, MCP_HOST_TOKEN: deviceToken,
        HOST_TOKEN: "h".repeat(32), ACCESS_TOKEN: "a".repeat(32), OWNER_ONLY:"true",
        ORACLE_KEY:"k".repeat(64), ORACLE_URL:"https://example.org/remoteagent",
      },
      durableObjects: {
        DEVICES: { className: "DeviceHub", useSQLite: true },
        PAIRS: { className: "AssistancePair", useSQLite: true },
      },
      outboundService(request) {
        assert.equal(request.url, issuer + "/cdn-cgi/access/certs");
        return MFResponse.json({ keys: [key] });
      },
    }],
  }));
  url = new URL("/mcp", await mf.ready);
  await client.connect(new StreamableHTTPClientTransport(url, {
    requestInit: { headers: { "Cf-Access-Jwt-Assertion": await sign(audience) } },
  }));
});

after(async () => {
  await client.close();
  await mf?.dispose();
});

test("reject missing, expired and wrong-audience assertions and wrong device token", async () => {
  for (const token of ["", await sign("other"), await sign(audience, 1)]) {
    const headers = token ? { "Cf-Access-Jwt-Assertion": token } : {};
    assert.equal((await fetch(url, { method: "POST", headers })).status, 401);
  }
  const response = await mf.dispatchFetch("https://local.invalid/v2/device", {
    headers: { Upgrade: "websocket", Authorization: "Bearer " + "a".repeat(32) },
  });
  assert.equal(response.status, 401);
});

async function call(name, args = {}) {
  const result = await client.callTool({ name, arguments: args });
  assert.ok(!result.isError, "MCP tool error: " + JSON.stringify(result.content));
  return result.structuredContent;
}

test("Streamable HTTP negotiation and discovery for 2025 clients", async () => {
  const protocolVersion = "2025-06-18";
  async function request(method, params) {
    const response = await fetch(url, {
      method: "POST", headers: {
        Accept: "application/json, text/event-stream", "Content-Type": "application/json",
        "MCP-Protocol-Version": protocolVersion, "Cf-Access-Jwt-Assertion": await sign(audience),
      },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }),
    });
    const raw = await response.text();
    assert.equal(response.status, 200, raw);
    const data = raw.match(/^data: *(\{.*\})/m)?.[1] ?? raw;
    const reply = JSON.parse(data);
    assert.ok(reply.result, data);
    return reply.result;
  }
  const init = await request("initialize", { protocolVersion, capabilities: {}, clientInfo: { name: "legacy", version: "1" } });
  assert.equal(init.protocolVersion, protocolVersion);
  assert.equal((await request("tools/list", {})).tools.length, 31);
  const list = await request("tools/call", { name: "list_devices", arguments: {} });
  assert.deepEqual(JSON.parse(list.content[0].text).devices, []);
});

test("discover all tools offline and call a simulated device over WebSocket", async t => {
  const { tools } = await client.listTools();
  assert.deepEqual(tools.map(t => t.name).sort(), [
    "create_pairing_code", "directory_tree", "download_file", "edit_file", "get_disk", "get_file_info", "get_hardware", "get_system",
    "get_task_history", "get_task_status", "grep_files", "list_devices", "list_disks", "list_files",
    "list_processes", "list_software", "manage_file", "read_file", "read_lines", "read_multiple_files", "read_task_output",
    "request_admin_pwsh", "revoke_pairing", "run_command", "search_files", "set_device_note", "stop_task", "take_screenshot",
    "wait_tasks", "write_file", "write_stdin",
  ]);
  for (const tool of tools) assert.equal(tool.annotations.readOnlyHint, !["create_pairing_code", "revoke_pairing", "request_admin_pwsh", "run_command", "stop_task", "edit_file", "write_file", "manage_file", "download_file", "set_device_note", "write_stdin"].includes(tool.name));
  assert.deepEqual((await call("list_devices")).devices, []);
  const connect = name => mf.dispatchFetch("https://local.invalid/v2/device", { headers: {
    Upgrade: "websocket", Authorization: "Bearer " + deviceToken,
    "X-RA-Name": name, "X-RA-OS": "linux", "X-RA-Arch": "amd64",
    "X-RA-Version": "0.2.1", "X-RA-Control": "true",
  } });
  const response = await connect("box");
  assert.equal(response.status, 101);
  const ws = response.webSocket;
  ws.accept();
  t.after(() => ws.close());
  const calls = [];
  ws.addEventListener("message", event => {
    const request = JSON.parse(event.data);
    calls.push(request);
    const result = request.tool === "take_screenshot" ? { mime_type: "image/jpeg", width: 1000, data: "abcd".repeat(50000) }
      : request.tool === "get_system" ? { cpu_percent: 12.5 } : { received: request.arguments };
    ws.send(JSON.stringify({ id: request.id, result }));
  });
  assert.equal((await call("list_devices")).devices[0].name, "box");
  assert.equal((await call("get_system", { device: "box" })).cpu_percent, 12.5);
  assert.equal(calls.length, 1);
  assert.deepEqual(calls[0], { id: calls[0].id, tool: "get_system", arguments: {} });
  for (const [name, args] of [
    ["get_disk", {}], ["get_hardware", {}],
    ["list_processes", { query: "sync", offset: 10, limit: 20 }],
    ["list_software", { query: "app" }], ["run_command", { command: "hostname" }],
    ["get_task_status", {}], ["read_task_output", { task_id: "a".repeat(32), offset: 7 }],
  ]) {
    const result = await call(name, { device: "box", ...args });
    assert.equal(calls.at(-1).tool, name);
    assert.deepEqual(result.received, args);
  }
  for (const [name, args] of [
    ["list_processes", { limit: 101 }], ["get_task_status", { task_id: "wrong" }],
    ["run_command", { command: "hostname", args: ["extra"] }],
    ["request_admin_pwsh", { command: " " }],
    ["request_admin_pwsh", { command: "Get-Date", confirm: true }],
  ]) {
    const result = await client.callTool({ name, arguments: { device: "box", ...args } });
    assert.equal(result.isError, true);
  }
  assert.equal(calls.length, 8, "invalid inputs must not reach the device");
  const screen = await client.callTool({ name: "take_screenshot", arguments: { device: "box" } });
  assert.equal(screen.content[0].type, "image");
  assert.equal(screen.content[0].mimeType, "image/jpeg");
  assert.equal(screen.content[0].data.length, 200000);
  assert.equal(screen.structuredContent.width, 1000);
  assert.equal(screen.structuredContent.data, undefined);
  const offline = await client.callTool({ name: "get_system", arguments: { device: "absent" } });
  assert.equal(offline.isError, true);
  assert.equal((await connect("box")).status, 409);
  const other = (await connect("other")).webSocket;
  other.accept();
  other.addEventListener("message", () => other.close());
  assert.deepEqual((await call("list_devices")).devices.map(d => d.name), ["box", "other"]);
  const lost = await client.callTool({ name: "run_command", arguments: { device: "other", command: "hostname" } });
  assert.equal(lost.isError, true);
  assert.equal(JSON.parse(lost.content[0].text).error.code, "result_unknown");
  assert.deepEqual((await call("list_devices")).devices.map(d => d.status), ["online", "offline"]);
  await call("set_device_note", {device: "other", note: "客厅电脑"});
  assert.equal((await call("list_devices")).devices.find(d => d.name === "other").note, "客厅电脑");
  assert.equal(calls.length, 9, "the other device must not receive the lost request");
  const request = await call("request_admin_pwsh", { device: "box", command: "Get-Date" });
  assert.deepEqual(request.received, { command: "Get-Date" });
});

test("only authenticated MCP issues codes, one redemption, independent credentials and revocation", async t => {
  for (const path of ["/issue", "/revoke", "/redeem"]) {
    assert.equal((await fetch(new URL(path, url), { method: "POST" })).status, 404);
  }
  const key = "ra_device_" + randomBytes(32).toString("hex");
  const digest = createHash("sha256").update(key).digest("hex");
  const redeem = code => fetch(new URL("/v2/pair", url), { method: "POST",
    headers: { Authorization: "Bearer " + code, "X-RA-Device-Key": digest } });
  const first = await call("create_pairing_code");
  assert.match(first.code, /^\d{6}$/);
  assert.equal(first.expires_in_seconds, 180);
  const wrong = first.code === "000000" ? "999999" : "000000";
  for (let i = 0; i < 5; i++) assert.equal((await redeem(wrong)).status, 401);
  assert.equal((await redeem(first.code)).status, 401);
  const { code } = await call("create_pairing_code");
  const results = await Promise.all([redeem(code), redeem(code)]);
  assert.deepEqual(results.map(r => r.status).sort(), [200, 401]);
  const success = results.find(r => r.ok);
  assert.equal(success.headers.get("Cache-Control"), "no-store");
  const { name } = await success.json();
  assert.match(name, /^pc-[a-f0-9]{8}$/);
  const connect = (alias, secret) => mf.dispatchFetch("https://local.invalid/v2/device", { headers: {
    Upgrade: "websocket", Authorization: "Bearer " + secret, "X-RA-Name": alias,
    "X-RA-OS": "linux", "X-RA-Arch": "amd64", "X-RA-Version": "0.2.1", "X-RA-Control": "true",
  } });
  assert.equal((await connect("other", key)).status, 401);
  assert.equal((await connect(name, deviceToken)).status, 401);
  const joined = await connect(name, key);
  assert.equal(joined.status, 101);
  const ws = joined.webSocket;
  ws.accept();
  t.after(() => ws.close());
  assert.equal((await call("revoke_pairing", {device: name})).revoked, true);
  assert.equal((await connect(name, key)).status, 401);
});

test("one owner login per computer, approved relay tickets, live revocation",()=>checkDesktop(mf,call,url));

async function waitFor(check) {
  for (let i = 0; i < 80; i++) {
    const value = await check();
    if (value) return value;
    await delay(100);
  }
  assert.fail("Timed out waiting for host");
}

test("single-file RemoteAgent reports metrics and transfers files and runs commands through MCP", { skip: !host }, async t => {
  assert.ok(isAbsolute(host), "RA_MCP_TEST_HOST must be an absolute path");
  const root = await mkdtemp(join(tmpdir(), "ra-mcp-"));
  const home = join(root, "host");
  // Let RemoteAgent create the directory with the platform's private permissions.
  const env = { RA_MCP_HOST_TOKEN: deviceToken };
  for (const name of ["PATH", "SystemRoot", "TEMP", "TMP", "PATHEXT", "WINDIR", "LANG"]) {
    if (process.env[name]) env[name] = process.env[name];
  }
  if (process.env.RA_MCP_TEST_SCREEN === "1") {
    for (const name of ["DISPLAY", "XAUTHORITY", "WAYLAND_DISPLAY", "XDG_SESSION_TYPE", "HOME"]) {
      if (process.env[name]) env[name] = process.env[name];
    }
  }
  const options = { cwd: root, windowsHide: true, env };
  let child;
  t.after(async () => {
    if (child?.exitCode === null && child.signalCode === null) {
      const done = once(child, "exit");
      child.kill();
      await done;
    }
    await rm(root, { recursive: true, force: true, maxRetries: 3 });
  });
  execFileSync(host, ["--home", home, "host", "config"], options);
  child = spawn(host, ["--home", home, "host", "serve", "--mcp", url.origin, "--name", "test"], {
    ...options, stdio: ["ignore", "ignore", "pipe"],
  });
  let stderr = "";
  child.stderr.setEncoding("utf8").on("data", chunk => { stderr += chunk; });
  const device = await waitFor(async () => {
    assert.equal(child.exitCode, null, stderr);
    return (await call("list_devices")).devices.find(d => d.name === "test");
  });
  assert.equal(device.control, true);
  assert.equal(device.status, "online");
  const args = { device: device.name };
  // A headless host cannot display a local review prompt.
  const notice = await client.callTool({ name: "request_admin_pwsh", arguments: { ...args, command: "Get-Date" } });
  assert.equal(notice.isError, true);
  assert.equal(JSON.parse(notice.content[0].text).error.code, "unsupported");
  if (process.env.RA_MCP_TEST_SCREEN === "1") {
    const screen = await client.callTool({ name: "take_screenshot", arguments: args });
    assert.ok(!screen.isError, screen.isError ? screen.content[0].text : undefined);
    assert.equal(screen.content[0].type, "image");
    assert.equal(screen.content[0].mimeType, "image/jpeg");
    const jpeg = Buffer.from(screen.content[0].data, "base64");
    assert.equal(jpeg.readUInt16BE(0), 0xffd8);
    assert.equal(jpeg.readUInt16BE(jpeg.length - 2), 0xffd9);
    assert.ok(screen.structuredContent.width > 0 && screen.structuredContent.height > 0);
  }
  const system = await call("get_system", args);
  assert.equal(system.hostname, hostname());
  assert.ok(system.uptime_seconds >= 0);
  const disk = await call("get_disk", args);
  assert.ok(disk.total > 0);
  if (process.platform === "win32") {
    assert.ok(disk.fstype);
    assert.equal(disk.inodesTotal, undefined);
  }
  async function resultOf(result) {
    if (!result.task_id) return result;
    const task = { ...args, task_id: result.task_id };
    const status = await waitFor(async () => {
      const s = await call("get_task_status", task);
      return s.state !== "running" && s;
    });
    assert.equal(status.state, "exited", JSON.stringify(status));
    return (await call("read_task_output", task)).result;
  }
  assert.ok((await resultOf(await call("list_disks", args))).partitions.length >= 1);
  assert.ok((await resultOf(await call("get_hardware", args))).logical_cpus > 0);
  const processes = await resultOf(await call("list_processes", { ...args, limit: 1 }));
  assert.ok(processes.processes.length <= 1);
  const refresh = await call("list_software", { ...args, refresh: true, limit: 2 });
  assert.match(refresh.task_id, /^[a-f0-9]{32}$/);
  const packages = await resultOf(refresh);
  assert.ok(packages.lines.length <= 2);
  assert.deepEqual((await call("list_software", { ...args, limit: 2 })).lines, packages.lines);
  await call("manage_file", { ...args, action: "mkdir", path: "transfer" });
  const file = { ...args, path: "transfer/test.bin", encoding: "base64" };
  const payload = Buffer.alloc(65536, 0xfa);
  const { next_offset } = await call("write_file", { ...file, data: payload.toString("base64") });
  assert.equal(next_offset, payload.length);
  const complete = await call("write_file", { ...file, data: "AA==", offset: next_offset, total_bytes: 65537 });
  assert.equal(complete.progress_percent, 100);
  assert.equal((await call("get_file_info", { ...args, path: file.path })).size_bytes, 65537);
  assert.equal((await call("list_files", { ...args, path: "transfer" })).entries[0].size, 65537);
  const chunk = await call("read_file", file);
  assert.equal(chunk.eof, false);
  assert.equal(chunk.data, payload.toString("base64"));
  assert.equal((await call("read_file", { ...file, offset: chunk.next_offset })).data, "AA==");
  await call("manage_file", { ...args, action: "move", path: file.path, destination: "transfer/moved" });
  assert.deepEqual(await readFile(join(root, "transfer/moved")), Buffer.concat([payload, Buffer.from([0])]));
  await call("manage_file", { ...args, action: "delete", path: "transfer/moved" });
  const text = { ...args, path: "transfer/demo.txt" };
  await call("write_file", { ...text, data: "hello\n世界\n" });
  const search = await call("search_files", { ...args, path: "transfer", pattern: "*.txt", yield_time_ms: 0 });
  assert.ok(search.task_id);
  assert.equal((await resultOf(search)).matches[0].path, "demo.txt");
  assert.equal((await call("grep_files", { ...args, path: "transfer", query: "世界" })).matches[0].line, 2);
  assert.deepEqual((await call("read_lines", { ...text, start_line: 2 })).lines, ["世界"]);
  const batch = await call("read_multiple_files", { ...args, paths: [text.path, "transfer/missing"], yield_time_ms: 0 });
  const tree = await call("directory_tree", { ...args, path: "transfer", yield_time_ms: 0 });
  const waited = await call("wait_tasks", { ...args, task_ids: [batch.task_id, tree.task_id], mode: "all", yield_time_ms: 5000 });
  assert.ok(waited.ready && !waited.timed_out);
  assert.equal(waited.completed, 2);
  assert.deepEqual(waited.tasks.map(t => t.task_id), [batch.task_id, tree.task_id]);
  const files = (await resultOf(batch)).files;
  assert.equal(files[0].data, "hello\n世界\n");
  assert.equal(files[1].error.code, "not_found");
  assert.deepEqual((await resultOf(tree)).entries, ["demo.txt"]);
  const edit = { ...text, edits: [{old_text: "hello", new_text: "你好"}, {old_text: "世界", new_text: "world"}] };
  const plan = await resultOf(await call("edit_file", { ...edit, dry_run: true }));
  assert.equal(plan.applied, false);
  assert.equal((await call("read_file", text)).data, files[0].data);
  const changed = await resultOf(await call("edit_file", { ...edit, expected_sha256: plan.before_sha256 }));
  assert.ok(changed.applied);
  assert.equal(changed.after_sha256, plan.after_sha256);
  assert.equal((await call("read_file", text)).data, "你好\nworld\n");
  const input = await call("run_command", { ...args, interactive: true, command: process.platform === "win32"
    ? "[Console]::WriteLine([Console]::ReadLine())" : "read x; echo \"$x\"" });
  const interactive = { ...args, task_id: input.task_id };
  await call("write_stdin", { ...interactive, chars: "hello-stdin\n", input_seq: 1 });
  const lines = await call("read_task_output", { ...interactive, yield_time_ms: 5000 });
  assert.match(lines.chunks.map(c => c.text).join(""), /hello-stdin/);
  const { task_id } = await call("run_command", { ...args, command: "hostname" });
  assert.match(task_id, /^[a-f0-9]{32}$/);
  const task = { ...args, task_id };
  const status = await waitFor(async () => {
    const result = await call("get_task_status", task);
    return result.exit_code !== null && result;
  });
  assert.equal(status.exit_code, 0);
  assert.ok((await call("get_task_status", args)).tasks.some(t => t.task_id === task_id && t.request_id));
  const output = await call("read_task_output", task);
  assert.equal(output.chunks.map(c => c.text).join("").trim(), hostname());
  const log = await call("run_command", { ...args, command: "echo build; echo error-demo; echo done" });
  const finished = await call("wait_tasks", { ...args, task_ids: [log.task_id], yield_time_ms: 5000 });
  assert.ok(finished.ready);
  const view = { ...args, task_id: log.task_id };
  const summary = await call("read_task_output", { ...view, mode: "summary" });
  assert.equal(summary.error_lines, 1);
  assert.deepEqual(summary.lines.map(l => l.text), ["build", "error-demo", "done"]);
  const errors = await call("read_task_output", { ...view, mode: "errors", context_lines: 0 });
  assert.deepEqual(errors.lines.map(l => l.text), ["error-demo"]);
  assert.match((await call("read_task_output", { ...view, offset: errors.lines[0].offset })).chunks[0].text, /^error-demo/);
  const tail = await call("read_task_output", { ...view, mode: "tail", lines: 1, filter: "build|done" });
  assert.deepEqual(tail.lines.map(l => l.text), ["done"]);
  const fast = await call("read_task_output", { ...view, mode: "fast_tail", lines: 1, filter: "build|done" });
  assert.deepEqual(fast.lines, tail.lines);
  assert.equal(fast.mode, "fast_tail");
  assert.equal(fast.next_offset, tail.next_offset);
  assert.equal(fast.truncated, true);
  for (const field of ["total_lines", "matched_lines", "error_lines", "pass_lines"]) assert.ok(!(field in fast));
  assert.deepEqual((await call("read_task_output", { ...task, offset: output.next_offset })).chunks, []);
  const history = await call("get_task_history", args);
  assert.ok(history.tasks.some(t => t.task_id === task_id));
  const done = once(child, "exit");
  child.kill();
  await done;
  const offline = await waitFor(async () =>
    (await call("list_devices")).devices.find(d => d.name === device.name && d.status === "offline"));
  assert.equal(offline.agent_version, device.agent_version);
  assert.equal(offline.platform, device.platform);
  assert.ok(offline.offline_seconds >= 0 && Date.parse(offline.last_seen));
});
