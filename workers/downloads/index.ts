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
    files.push({ name: a.name, size: a.size, digest: a.digest });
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
    const key = new Request(url.origin + "/single-file" + url.pathname);
    const cache = caches.default;
    const hit = await cache.match(key);
    if (hit) return request.method === "HEAD" ? new Response(null, hit) : hit;

    // GitHub redirects to a signed release asset. Resolve it at the edge.
    const asset = await fetch(update?.url ?? releases + "latest/download/" + file, {
      method: file ? request.method : "GET",
      redirect: "follow",
      headers: { "User-Agent": "RemoteAgent-Downloads", "Accept-Encoding": "identity" },
    }).catch(() => null);
    if (!asset || asset.status !== 200 || (file && asset.headers.get("Content-Type")?.startsWith("text/"))) {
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
      "Content-Disposition": `attachment; filename="${file}"`,
      "X-Content-Type-Options": "nosniff",
      "Cache-Control": update ? "public, max-age=86400" : "public, max-age=300",
    });
    const size = asset.headers.get("Content-Length");
    if (size) headers.set("Content-Length", size);
    const response = new Response(asset.body, { headers });
    if (request.method === "GET") ctx.waitUntil(cache.put(key, response.clone()));
    return response;
  },
} satisfies ExportedHandler;
