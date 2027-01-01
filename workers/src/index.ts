import { mcpRequest } from "./mcp.ts";
import { home } from "./home.ts";
import { ticket, roomProof } from "./pairing.ts";
export { PairDesk } from "./pairing.ts";
export { DeviceHub } from "./device-hub.ts";

interface Env {
  ACCESS_TOKEN: string;
  HOST_TOKEN: string;
  PAIRS: DurableObjectNamespace;
  ORACLE_KEY?: string;
  OWNER_ONLY?: string;
  DEVICES: DurableObjectNamespace;
  MCP_HOST_TOKEN?: string;
  ACCESS_TEAM?: string;
  ACCESS_AUD?: string;
}

const maxLinks = 16;
const maxMessage = 64 * 1024;
const encoder = new TextEncoder();

function validToken(token: string): boolean {
  return typeof token === "string" && token.length >= 32 && token.length <= 4096 &&
    /^[A-Za-z0-9._~+/-]+=*$/.test(token);
}

function authorized(header: string | null, token: string): boolean {
  const actual = encoder.encode(header ?? "");
  const expected = encoder.encode(`Bearer ${token}`);
  const sameLength = actual.byteLength === expected.byteLength;
  const sameBytes = crypto.subtle.timingSafeEqual(actual, sameLength ? expected : actual);
  return sameLength && sameBytes;
}

function reject(status: number, headers: Record<string, string> = {}): Response {
  return new Response(null, { status, headers: { "Cache-Control": "no-store", ...headers } });
}

async function join(request: Request, env: Env): Promise<Response> {
  const role = request.headers.get("X-RA-Role");
  const pair = request.headers.get("X-RA-Pair");
  if ((role !== "host" && role !== "controller") || !pair || !/^[a-f0-9]{64}$/.test(pair)) {
    return reject(400);
  }
  if (!env.PAIRS || !validToken(env.ACCESS_TOKEN) || !validToken(env.HOST_TOKEN) ||
      env.HOST_TOKEN === env.ACCESS_TOKEN) {
    return reject(503);
  }
  const token = role === "host" ? env.HOST_TOKEN : env.ACCESS_TOKEN;
  const auth = request.headers.get("Authorization");
  const scoped = auth?.startsWith("Bearer ra3.") && authorized(auth, await ticket(token,role,pair));
  if (!scoped && (env.OWNER_ONLY==="true" || !authorized(auth, token))) {
    return reject(401, { "WWW-Authenticate": "Bearer" });
  }
  // Only pass the verified role to this pair's object, never the bearer token.
  try {
    if (scoped) {
      const res=await env.DEVICES.getByName("personal").fetch("https://hub.invalid/rooms",{method:"POST"});
      if(!res.ok||!(await res.json<string[]>()).includes(pair)) return reject(403);
    }
    return await env.PAIRS.getByName(scoped ? "v3:"+pair : pair).fetch("https://pair.invalid/v2/ws", {
      headers: { Upgrade: "websocket", "X-RA-Role": role },
    });
  } catch {
    return reject(503);
  }
}

// The unique tag identifies one connection within a device pair. Both tags
// and attachments survive hibernation. A matched host is never reused.
interface Link {
  tag: string;
  matched: boolean;
}

export class AssistancePair implements DurableObject {
  private readonly state: DurableObjectState;

  constructor(state: DurableObjectState) {
    this.state = state;
  }

  async fetch(request: Request): Promise<Response> {
    if(request.method==="POST" && new URL(request.url).pathname==="/revoke"){
      await this.state.storage.put("revoked",true);
      for(const ws of this.state.getWebSockets()) if(ws.readyState===WebSocket.OPEN) ws.close(1008);
      return new Response(null,{status:204});
    }
    const role = request.headers.get("X-RA-Role");
    if (role !== "host" && role !== "controller") return reject(400);
    if(this.state.storage && await this.state.storage.get("revoked"))return reject(403);
    const hosts = this.state.getWebSockets("host");
    if (this.state.getWebSockets().length >= maxLinks * 2 || (role === "host" && hosts.length >= maxLinks)) {
      return reject(503);
    }
    // No awaits between finding the waiting host and marking it matched.
    const host = role === "controller" ? hosts.find(ws =>
      ws.readyState === WebSocket.OPEN && ws.deserializeAttachment()?.matched === false
    ) : undefined;
    if (role === "controller" && !host) return reject(503);

    const link: Link = { tag: host ? host.deserializeAttachment().tag : crypto.randomUUID(), matched: !!host };
    const { 0: client, 1: server } = new WebSocketPair();
    this.state.acceptWebSocket(server, [role, link.tag]);
    server.serializeAttachment(link);
    if (host) {
      host.serializeAttachment(link);
      try {
        host.send("ready");
      } catch {
        this.closeLink(server, 1011);
        return reject(503);
      }
    }
    return new Response(null, { status: 101, webSocket: client });
  }

  private peer(ws: WebSocket): WebSocket | undefined {
    const link: Link | null = ws.deserializeAttachment();
    if (!link?.matched) return;
    return this.state.getWebSockets(link.tag).find(s => s !== ws && s.readyState === WebSocket.OPEN);
  }

  private closeLink(ws: WebSocket, code: number): void {
    const peer = this.peer(ws);
    if (peer) peer.close(code);
    if (ws.readyState === WebSocket.OPEN) ws.close(code);
  }

  webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): void {
    if (typeof message === "string") return this.closeLink(ws, 1003);
    if (message.byteLength > maxMessage) return this.closeLink(ws, 1009);
    const peer = this.peer(ws);
    if (!peer) return this.closeLink(ws, 1008);
    if (peer.bufferedAmount > 1024 * 1024) return this.closeLink(ws, 1013);
    try {
      peer.send(message);
    } catch {
      this.closeLink(ws, 1011);
    }
  }

  webSocketClose(ws: WebSocket): void { this.closeLink(ws, 1000); }
  webSocketError(ws: WebSocket): void { this.closeLink(ws, 1011); }
}

async function device(request: Request, env: Env, token: string): Promise<Response> {
  const headers = new Headers({ Upgrade: "websocket" });
  const auth = request.headers.get("Authorization");
  if (!authorized(auth, token)) {
    const deviceToken = auth?.match(/^Bearer (ra_device_[a-f0-9]{64})$/)?.[1];
    if (!deviceToken) return reject(401, { "WWW-Authenticate": "Bearer" });
    const digest = await crypto.subtle.digest("SHA-256", encoder.encode(deviceToken));
    headers.set("X-RA-Device-Key", Array.from(new Uint8Array(digest), n => n.toString(16).padStart(2, "0")).join(""));
  }
  for (const key of ["Name", "OS", "Platform", "Arch", "Version", "Control"]) {
    const value = request.headers.get("X-RA-" + key);
    if (value) headers.set("X-RA-" + key, value);
  }
  // Never transparently retry an upgrade or a task on another connection.
  try {
    return await env.DEVICES.getByName("personal").fetch("https://hub.invalid/v2/device", { headers });
  } catch {
    return reject(503);
  }
}

export default {
  async fetch(request, env, ctx): Promise<Response> {
    const url = new URL(request.url);
    if(url.pathname==="/v3/relay/rooms"){
      if(url.protocol!=="https:"||/[?#]/.test(request.url)||request.method!=="POST"||
        !env.ORACLE_KEY||!validToken(env.ORACLE_KEY)||!authorized(request.headers.get("Authorization"),await roomProof(env.ORACLE_KEY)))return reject(401);
      return env.DEVICES.getByName("personal").fetch("https://hub.invalid/rooms",{method:"POST"});
    }
    if (url.pathname === "/" && url.protocol === "https:") return home(request.method);
    if (/^\/v3\/pair\/(new|claim|poll|approve|cancel|status|list)$/.test(url.pathname)) {
      if (url.protocol !== "https:" || /[?#]/.test(request.url) || request.method !== "POST" || Number(request.headers.get("Content-Length")) > 0)
        return reject(400);
      if (!env.DEVICES || !env.ACCESS_TEAM || !env.ACCESS_AUD || !env.PAIRS || !validToken(env.HOST_TOKEN) || !validToken(env.ACCESS_TOKEN) ||
          env.HOST_TOKEN === env.ACCESS_TOKEN) return reject(503);
      const headers = new Headers();
      const login=request.headers.get("Authorization")?.match(/^Bearer (ra_device_[a-f0-9]{64})$/)?.[1];
      if(!login)return reject(401);
      const digest=await crypto.subtle.digest("SHA-256",encoder.encode(login));
      headers.set("X-RA-Device-Key",Array.from(new Uint8Array(digest),n=>n.toString(16).padStart(2,"0")).join(""));
      for (const name of ["X-RA-Session","X-RA-ID","X-RA-Code","X-RA-Peer","X-RA-LAN","CF-Connecting-IP"]) {
        const value = request.headers.get(name);
        if (value) headers.set(name,value);
      }
      return env.DEVICES.getByName("personal").fetch("https://desk.invalid"+url.pathname,{method:"POST",headers});
    }
    const mcp = url.pathname === "/mcp";
    const pair = url.pathname === "/v2/pair";
    if (!mcp && !pair && url.pathname !== "/v2/ws" && url.pathname !== "/v2/device") return reject(404);
    if (url.protocol !== "https:" || /[?#]/.test(request.url)) return reject(400);
    if (url.pathname !== "/v2/ws") {
      const token = env.MCP_HOST_TOKEN;
      if (!env.ACCESS_TEAM || !env.ACCESS_AUD || !env.DEVICES || !token || !validToken(token) ||
          token === env.ACCESS_TOKEN || token === env.HOST_TOKEN) return reject(503);
      if (mcp) return mcpRequest(request, env.ACCESS_TEAM, env.ACCESS_AUD, env.DEVICES, ctx);
      if (pair) {
        if (request.method !== "POST") return reject(405, { Allow: "POST" });
        const auth = request.headers.get("Authorization") ?? "";
        const key = request.headers.get("X-RA-Device-Key") ?? "";
        if (!/^Bearer [0-9]{6}$/.test(auth) || !/^[a-f0-9]{64}$/.test(key)) return reject(401);
        try {
          return await env.DEVICES.getByName("personal").fetch("https://hub.invalid/redeem", {
            method: "POST", headers: { Authorization: auth, "X-RA-Device-Key": key },
          });
        } catch {
          return reject(503);
        }
      }
    }
    if (request.method !== "GET") return reject(405, { Allow: "GET" });
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return reject(426, { Upgrade: "websocket" });
    }

    return url.pathname === "/v2/device" ? device(request, env, env.MCP_HOST_TOKEN!) : join(request, env);
  },
} satisfies ExportedHandler<Env>;
