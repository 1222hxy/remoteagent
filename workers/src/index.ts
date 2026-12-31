interface Env {
  ORIGIN_URL: string;
  ACCESS_TOKEN: string;
  ORIGIN_TOKEN: string;
}

const path = "/v1/ws";
const encoder = new TextEncoder();

function originURL(value: string): string | null {
  // Validate the raw authority before URL normalizes paths or empty delimiters.
  if (typeof value !== "string" ||
      !/^https:\/\/(?:[a-z0-9.-]+|\[[a-f0-9:.]+\])(?::\d{1,5})?$/i.test(value)) {
    return null;
  }
  try {
    const url = new URL(value);
    return url.port === "0" ? null : url.origin + path;
  } catch {
    return null;
  }
}

function validToken(token: string): boolean {
  return typeof token === "string" && token.length >= 32 && /^[A-Za-z0-9._~+/-]+=*$/.test(token);
}

function authorized(header: string | null, token: string): boolean {
  const actual = encoder.encode(header ?? "");
  const expected = encoder.encode(`Bearer ${token}`);
  const sameLength = actual.byteLength === expected.byteLength;
  const sameBytes = crypto.subtle.timingSafeEqual(actual, sameLength ? expected : actual);
  return sameLength && sameBytes;
}

function handshake(source: Headers, fields: string[]): Headers {
  const headers = new Headers({ Upgrade: "websocket", Connection: "Upgrade" });
  for (const field of fields) {
    const value = source.get(field);
    if (value !== null) headers.set(field, value);
  }
  return headers;
}

function reject(status: number, headers: Record<string, string> = {}): Response {
  return new Response(null, { status, headers: { "Cache-Control": "no-store", ...headers } });
}

export default {
  async fetch(request, env): Promise<Response> {
    const url = new URL(request.url);
    if (url.pathname !== path) return reject(404);
    if (url.protocol !== "https:" || /[?#]/.test(request.url)) return reject(400);
    if (request.method !== "GET") return reject(405, { Allow: "GET" });
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return reject(426, { Upgrade: "websocket" });
    }

    const target = originURL(env.ORIGIN_URL);
    if (!target || !validToken(env.ACCESS_TOKEN) || !validToken(env.ORIGIN_TOKEN) ||
        env.ACCESS_TOKEN === env.ORIGIN_TOKEN) {
      return reject(503);
    }
    if (!authorized(request.headers.get("Authorization"), env.ACCESS_TOKEN)) {
      return reject(401, { "WWW-Authenticate": "Bearer" });
    }

    const headers = handshake(request.headers, [
      "Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Protocol", "Sec-WebSocket-Extensions",
    ]);
    headers.set("Authorization", `Bearer ${env.ORIGIN_TOKEN}`);
    try {
      const upstream = await fetch(target, { method: "GET", headers, redirect: "manual" });
      if (upstream.status !== 101 || !upstream.webSocket) {
        await upstream.body?.cancel();
        return reject(502);
      }
      // Hand the upgraded connection back to the runtime without reading frames.
      return new Response(null, {
        status: 101,
        webSocket: upstream.webSocket,
        headers: handshake(upstream.headers, [
          "Sec-WebSocket-Accept", "Sec-WebSocket-Protocol", "Sec-WebSocket-Extensions",
        ]),
      });
    } catch {
      return reject(502);
    }
  },
} satisfies ExportedHandler<Env>;
