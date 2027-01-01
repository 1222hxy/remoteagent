import { DesktopRegistry, type Keys } from "./pairing.ts";
const namePattern = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$/;
export const writes = new Set(["run_command", "request_admin_pwsh", "stop_task", "write_file", "manage_file", "write_stdin", "download_file", "edit_file"]);
const controlTools = new Set([...writes, "take_screenshot", "list_files", "read_file", "get_file_info", "search_files", "grep_files", "read_lines", "read_multiple_files", "directory_tree"]);
const tools = new Set([
  "get_system", "get_hardware", "get_disk", "list_processes", "list_software",
  "wait_tasks", "get_task_status", "read_task_output", "list_disks", "get_task_history", ...controlTools,
]);

export function lostReply(tool: string, message: string) {
  if (tool === "request_admin_pwsh") return { code: "result_unknown", message: message + "，请向本机用户核实是否收到提示，不要自动重试。" };
  if (tool === "set_device_note" || tool === "create_pairing_code" || tool === "revoke_pairing") return {code:"result_unknown", message};
  if (!writes.has(tool)) return { code: "unreachable", message };
  const hint = ["run_command", "stop_task", "write_stdin", "download_file"].includes(tool)
    ? "，请先调用 get_task_status 核对任务状态，避免重复执行。"
    : "，请先检查文件状态，避免重复操作。";
  return { code: "result_unknown", message: message + hint };
}

const maxMessage = 128 * 1024;
const encoder = new TextEncoder();

interface Device {
  name: string;
  os: string;
  arch: string;
  platform?: string;
  version: string;
  control: boolean;
}

function deviceInfo(headers: Headers): Device | undefined {
  const name = headers.get("X-RA-Name") ?? "";
  const os = headers.get("X-RA-OS") ?? "";
  const platform = headers.get("X-RA-Platform") ?? undefined;
  if (platform && !/^[ -~]{1,128}$/.test(platform)) return;
  const arch = headers.get("X-RA-Arch") ?? "";
  const version = headers.get("X-RA-Version") ?? "";
  const control = headers.get("X-RA-Control");
  if (!namePattern.test(name) || (os !== "windows" && os !== "linux") ||
      !/^[a-z0-9_]{1,32}$/.test(arch) || !/^[A-Za-z0-9][A-Za-z0-9._+-]{0,62}$/.test(version) ||
      control !== "true") {
    return;
  }
  return { name, os, platform, arch, version, control: true };
}

type Reply = { result: unknown } | { error: { code: string; message: string } };
type Pending = {
  ws: WebSocket;
  tool: string;
  timer: ReturnType<typeof setTimeout>;
  resolve: (reply: Reply) => void;
};

function error(code: string, message: string): Reply {
  return { error: { code, message } };
}

function record(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function tooLarge(text: string, limit = maxMessage): boolean {
  return text.length > limit || encoder.encode(text).byteLength > limit;
}

// Only /redeem and the authenticated device upgrade are forwarded from
// the public router. Issuing and revoking grants requires authenticated MCP.
export class DeviceHub implements DurableObject {
  private readonly state: DurableObjectState;
  private readonly sql: SqlStorage;
  private readonly pending = new Map<string, Pending>();

  private desktop: DesktopRegistry;
  constructor(state: DurableObjectState, env: Keys) {
    this.desktop = new DesktopRegistry(state,env);
    this.state = state;
    this.sql = state.storage.sql;
    this.sql.exec(`CREATE TABLE IF NOT EXISTS known_devices (
      name TEXT PRIMARY KEY, metadata TEXT NOT NULL, connection TEXT NOT NULL, last_seen TEXT NOT NULL
    )`);
    this.sql.exec("CREATE TABLE IF NOT EXISTS device_notes (name TEXT PRIMARY KEY, note TEXT NOT NULL)");
    this.sql.exec("CREATE TABLE IF NOT EXISTS pairing_code (slot INTEGER PRIMARY KEY, code TEXT, expires INTEGER, attempts INTEGER)");
    this.sql.exec("CREATE TABLE IF NOT EXISTS device_keys (name TEXT PRIMARY KEY, digest TEXT NOT NULL UNIQUE)");
  }

  private async annotate(request: Request): Promise<Response> {
    const name = request.headers.get("X-RA-Name") ?? "";
    const note = (await request.text()).trim();
    if (!namePattern.test(name) || note.length > 100 || /[\x00-\x1f\x7f]/.test(note)) {
      return Response.json(error("invalid_argument", "备注最多 100 个字符，不能包含控制字符"));
    }
    if (![...this.sql.exec("SELECT 1 FROM known_devices WHERE name = ?", name)].length) {
      return Response.json(error("not_found", "设备不存在"));
    }
    if (note) this.sql.exec("INSERT OR REPLACE INTO device_notes VALUES (?, ?)", name, note);
    else this.sql.exec("DELETE FROM device_notes WHERE name = ?", name);
    return Response.json({ result: { name, note } });
  }

  private issue(): Response {
    let n: number;
    do { n = crypto.getRandomValues(new Uint32Array(1))[0]; } while (n >= 4294000000);
    const code = String(n % 1000000).padStart(6, "0");
    const expires = Date.now() + 180000;
    this.sql.exec("INSERT OR REPLACE INTO pairing_code VALUES (1, ?, ?, 5)", code, expires);
    return Response.json({ result: { code, expires_at: new Date(expires).toISOString(), expires_in_seconds: 180 } },
      { headers: { "Cache-Control": "no-store" } });
  }

  // No await between checking the shared attempt budget and consuming
  // this code. SQLite keeps both across hibernation and reconnects.
  private redeem(request: Request): Response {
    const code = request.headers.get("Authorization")?.match(/^Bearer ([0-9]{6})$/)?.[1];
    const digest = request.headers.get("X-RA-Device-Key") ?? "";
    const headers = { "Cache-Control": "no-store" };
    const denied = () => new Response(null, { status: 401, headers });
    if (!code || !/^[a-f0-9]{64}$/.test(digest)) return denied();
    const [row] = this.sql.exec<{ code: string; expires: number; attempts: number }>(
      "SELECT code, expires, attempts FROM pairing_code WHERE slot = 1");
    if (!row || row.expires <= Date.now() || row.attempts <= 0) {
      if (row) this.sql.exec("DELETE FROM pairing_code");
      return denied();
    }
    if (code !== row.code) {
      this.sql.exec("UPDATE pairing_code SET attempts = attempts - 1 WHERE slot = 1");
      return denied();
    }
    this.sql.exec("DELETE FROM pairing_code");
    const name = "pc-" + crypto.randomUUID().slice(0, 8);
    const [count] = this.sql.exec<{ total: number }>("SELECT COUNT(*) AS total FROM device_keys");
    if (count.total >= 256 || this.online(name).length ||
        [...this.sql.exec("SELECT 1 FROM known_devices WHERE name = ?", name)].length) {
      return new Response(null, { status: 409, headers });
    }
    this.sql.exec("INSERT OR IGNORE INTO device_keys VALUES (?, ?)", name, digest);
    if (![...this.sql.exec("SELECT 1 FROM device_keys WHERE name = ? AND digest = ?", name, digest)].length) {
      return new Response(null, { status: 409, headers });
    }
    return Response.json({ name }, { headers });
  }

  private revoke(name: string): Response {
    if (!namePattern.test(name) || ![...this.sql.exec("SELECT 1 FROM device_keys WHERE name = ?", name)].length) {
      return Response.json(error("not_found", "未找到该设备的配对授权"));
    }
    this.desktop.revoke(name);
    this.sql.exec("DELETE FROM device_keys WHERE name = ?", name);
    for (const ws of this.online(name)) this.disconnect(ws, 1008);
    return Response.json({ result: { device: name, revoked: true } });
  }

  private online(name?: string): WebSocket[] {
    return this.state.getWebSockets(name).filter(ws => ws.readyState === WebSocket.OPEN);
  }

  alarm() {return this.desktop.alarm();}

  fetch(request: Request): Response | Promise<Response> {
    const path = new URL(request.url).pathname;
    if (request.method === "POST") {
      if (path.startsWith("/v3/pair/")) return this.desktop.fetch(request);
      if (path === "/rooms") return Response.json(this.desktop.rooms(),{headers:{"Cache-Control":"no-store"}});
      if (path === "/note") return this.annotate(request);
      if (path === "/issue") return this.issue();
      if (path === "/redeem") return this.redeem(request);
      if (path === "/revoke") return this.revoke(request.headers.get("X-RA-Name") ?? "");
    }
    if (request.method === "GET" && path === "/v2/device") {
      const device = deviceInfo(request.headers);
      if (!device || request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
        return new Response(null, { status: 400 });
      }
      const digest = request.headers.get("X-RA-Device-Key");
      const [key] = this.sql.exec<{ digest: string }>("SELECT digest FROM device_keys WHERE name = ?", device.name);
      if ((key || digest !== null) && (!key || digest !== key.digest)) {
        return new Response(null, { status: 401 });
      }
      // A live device owns its name. Never redirect an in-flight call on reconnect.
      if (this.online(device.name).length) return new Response(null, { status: 409 });
      const { 0: client, 1: server } = new WebSocketPair();
      this.state.acceptWebSocket(server, [device.name]);
      const connection = crypto.randomUUID();
      server.serializeAttachment({ ...device, connection });
      this.sql.exec("INSERT OR REPLACE INTO known_devices VALUES (?, ?, ?, ?)",
        device.name, JSON.stringify(device), connection, new Date().toISOString());
      this.sql.exec(`DELETE FROM known_devices WHERE name IN
        (SELECT name FROM known_devices ORDER BY last_seen DESC, rowid DESC LIMIT -1 OFFSET 256)`);
      this.sql.exec("DELETE FROM device_notes WHERE name NOT IN (SELECT name FROM known_devices)");
      return new Response(null, { status: 101, webSocket: client });
    }
    if (request.method === "GET" && path === "/devices") {
      const now = new Date().toISOString();
      const known = new Map<string, Device & { status: string; last_seen: string; agent_version: string }>();
      for (const row of this.sql.exec<{ metadata: string; last_seen: string }>("SELECT metadata, last_seen FROM known_devices")) {
        const d = JSON.parse(row.metadata) as Device;
        known.set(d.name, { ...d, status: "offline", last_seen: row.last_seen, agent_version: d.version });
      }
      for (const ws of this.online()) {
        const { name, os, platform, arch, version, control } = ws.deserializeAttachment() as Device;
        known.set(name, { name, os, platform, arch, version, control: !!control, status: "online", last_seen: now, agent_version: version });
      }
      const logins=[...this.sql.exec<{name:string}>("SELECT name FROM device_keys")].map(r=>r.name);
      const notes = new Map<string, string>();
      for (const row of this.sql.exec<{name: string; note: string}>("SELECT name, note FROM device_notes")) notes.set(row.name, row.note);
      const devices = [...known.values()].map(({version, ...d}) => ({
        ...d, note: notes.get(d.name),
        ...(d.status === "offline" ? { offline_seconds: Math.max(0, Math.floor((Date.now() - Date.parse(d.last_seen)) / 1000)) } : {}),
      }));
      devices.sort((a, b) => a.name.localeCompare(b.name));
      return Response.json({ result: { devices, signed_in_devices:logins } });
    }
    if (request.method === "POST" && path === "/call") return this.call(request);
    return new Response(null, { status: 404 });
  }

  private async call(request: Request): Promise<Response> {
    const body: unknown = await request.json().catch(() => null);
    if (!record(body) || typeof body.device !== "string" || !namePattern.test(body.device) ||
        typeof body.tool !== "string" || !tools.has(body.tool) || !record(body.arguments)) {
      return Response.json(error("invalid_argument", "设备、工具名或参数无效"));
    }
    const { device, tool } = body;
    const [ws] = this.online(device);
    if (!ws) return Response.json(error("unreachable", "设备当前未连接"));
    if ((ws.deserializeAttachment() as Device).control !== true) {
      return Response.json(error("access_denied", "设备未授权控制，请重新启动新版执行端"));
    }
    if (this.pending.size >= 64 || ws.bufferedAmount > maxMessage) {
      return Response.json(error("busy", "设备通道繁忙，请稍后再试"));
    }

    const id = crypto.randomUUID().replaceAll("-", "");
    const frame = JSON.stringify({ id, tool, arguments: body.arguments });
    if (tooLarge(frame)) return Response.json(error("invalid_argument", "请求超过 128 KiB"));
    const reply = await new Promise<Reply>(resolve => {
      const timer = setTimeout(() => this.finish(id, writes.has(tool) ? "等待设备响应超时" : error("timeout", "等待设备响应超时")), 25_000);
      this.pending.set(id, { ws, tool, timer, resolve });
      try {
        ws.send(frame);
      } catch {
        this.disconnect(ws, 1011);
      }
    });
    return Response.json({ id, ...reply });
  }

  private finish(id: string, reply: Reply | string): void {
    const call = this.pending.get(id);
    if (!call) return;
    clearTimeout(call.timer);
    this.pending.delete(id);
    if (typeof reply === "string") {
      reply = { error: lostReply(call.tool, reply) };
    }
    call.resolve(reply);
  }

  webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): void {
    if (typeof message !== "string") return this.disconnect(ws, 1003);
    if (tooLarge(message, 2 * 1024 * 1024)) return this.disconnect(ws, 1009);
    let frame: unknown;
    try {
      frame = JSON.parse(message);
    } catch {
      return this.disconnect(ws, tooLarge(message) ? 1009 : 1007);
    }
    if (!record(frame) || typeof frame.id !== "string" || !/^[a-f0-9]{32}$/.test(frame.id)) {
      return this.disconnect(ws, 1008);
    }
    // Ignore late responses and never resolve a request for another device.
    const call = this.pending.get(frame.id);
    if (call?.ws !== ws) return;
    if (call.tool !== "take_screenshot" && tooLarge(message)) return this.disconnect(ws, 1009);
    if ("result" in frame && !("error" in frame)) {
      this.finish(frame.id, { result: frame.result });
    } else if (!("result" in frame) && record(frame.error) &&
               typeof frame.error.code === "string" && typeof frame.error.message === "string") {
      this.finish(frame.id, error(frame.error.code, frame.error.message));
    } else {
      this.disconnect(ws, 1008);
    }
  }

  private disconnect(ws: WebSocket, code: number): void {
    const device = ws.deserializeAttachment() as Device & { connection?: string };
    // A stale close event must not change the replacement socket's record.
    if (device.connection) {
      this.sql.exec("UPDATE known_devices SET last_seen = ?, connection = '' WHERE name = ? AND connection = ?",
        new Date().toISOString(), device.name, device.connection);
    }
    for (const [id, call] of this.pending) {
      if (call.ws === ws) this.finish(id, "设备连接已断开");
    }
    // Hibernating sockets can be CLOSING when the peer sends its close
    // frame. Acknowledge it even when the runtime hasn't auto-replied.
    if (ws.readyState !== WebSocket.CLOSED) ws.close(code);
  }

  webSocketClose(ws: WebSocket): void { this.disconnect(ws, 1000); }
  webSocketError(ws: WebSocket): void { this.disconnect(ws, 1011); }
}
