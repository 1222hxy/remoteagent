interface Installers {
  INSTALL_PS: string;
  INSTALL_SH: string;
}

// Only proxy official release files. Never forward the caller's headers or URL.
const assets = new Map([
  ["/dl/win.zip", "ra-host-windows-amd64.zip"],
  ["/dl/win", "ra-host-windows-amd64.tgz"],
  ["/dl/linux", "ra-host-linux-amd64.tgz"],
]);
const origin = "https://github.com/1222hxy/remoteagent/releases/latest/download/";

function error(status: number): Response {
  return new Response(null, { status, headers: { "Cache-Control": "no-store" } });
}

export default {
  async fetch(request, env, ctx): Promise<Response> {
    const url = new URL(request.url);
    const file = assets.get(url.pathname);
    const script = url.pathname === "/dl/ps" ? env.INSTALL_PS :
      url.pathname === "/dl/sh" ? env.INSTALL_SH : undefined;
    if ((!file && !script) || url.search || url.protocol !== "https:") return error(404);
    if (request.method !== "GET" && request.method !== "HEAD") {
      return new Response(null, { status: 405, headers: { Allow: "GET, HEAD" } });
    }

    if (script) {
      return new Response(request.method === "HEAD" ? null : script, {
        headers: {
          "Content-Type": "text/plain; charset=utf-8",
          "X-Content-Type-Options": "nosniff",
          "Cache-Control": "no-store",
        },
      });
    }
    const key = new Request(url.origin + url.pathname);
    const cache = caches.default;
    const hit = await cache.match(key);
    if (hit) return request.method === "HEAD" ? new Response(null, hit) : hit;

    // GitHub redirects to a signed release asset. Resolve it at the edge.
    const asset = await fetch(origin + file, {
      method: request.method,
      redirect: "follow",
      headers: { "User-Agent": "RemoteAgent-Downloads", "Accept-Encoding": "identity" },
    }).catch(() => null);
    if (!asset || asset.status !== 200 || asset.headers.get("Content-Type")?.startsWith("text/")) {
      return error(502);
    }

    const headers = new Headers({
      "Content-Type": "application/octet-stream",
      "Content-Disposition": `attachment; filename="${file}"`,
      "X-Content-Type-Options": "nosniff",
      "Cache-Control": "public, max-age=300",
    });
    const size = asset.headers.get("Content-Length");
    if (size) headers.set("Content-Length", size);
    const response = new Response(asset.body, { headers });
    if (request.method === "GET") ctx.waitUntil(cache.put(key, response.clone()));
    return response;
  },
} satisfies ExportedHandler<Installers>;
