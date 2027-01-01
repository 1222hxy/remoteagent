import { McpServer } from "@modelcontextprotocol/server";
import { createMcpHandler } from "agents/mcp/server";
import { createRemoteJWKSet, jwtVerify } from "jose";
import { z } from "zod";
import { lostReply, writes } from "./device-hub.ts";

// Access handles OAuth. Verify the application assertion forwarded by Access.
let cache: { issuer: string; keys: ReturnType<typeof createRemoteJWKSet> } | undefined;

async function authenticated(request: Request, team: string, audience: string) {
  const token = request.headers.get("Cf-Access-Jwt-Assertion");
  if (!token || !/^[a-z0-9][a-z0-9-]{0,62}$/.test(team)) return false;
  const issuer = "https://" + team + ".cloudflareaccess.com";
  if (cache?.issuer !== issuer) {
    cache = { issuer, keys: createRemoteJWKSet(new URL("/cdn-cgi/access/certs", issuer)) };
  }
  try {
    await jwtVerify(token, cache.keys, { issuer, audience, algorithms: ["RS256"], requiredClaims: ["exp"] });
    return true;
  } catch {
    return false;
  }
}

const alias = z.string().regex(/^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$/);
const device = alias.describe("Exact online device name from list_devices");
const task_id = z.string().regex(/^[0-9a-f]{32}$/).describe("Task ID returned by this device");
const offset = z.int().nonnegative().optional();
const target = z.strictObject({ device });
const yield_time_ms = z.int().min(0).max(5000).optional().describe("Wait up to this many ms. Zero returns a task ID immediately for background work.");
const deferred = target.extend({ yield_time_ms });
const page = z.strictObject({
  yield_time_ms,
  device,
  query: z.string().max(256).optional().describe("Case-insensitive substring to filter before paging"),
  offset: offset.describe("Row offset, initially 0"),
  limit: z.int().min(1).max(100).optional().describe("Rows per page, default 30"),
});

const path = z.string().min(1).max(4096).describe("Device path. Relative paths start at the host working directory.");
const encoding = z.enum(["utf8", "base64"]).optional().describe("Default utf8. Use base64 for binary transfers.");
const byteOffset = offset.describe("Byte offset, initially 0. Continue from next_offset.");

const search = z.strictObject({
  device, path: path.optional(), hidden: z.boolean().optional(), case_sensitive: z.boolean().optional(),
  offset, limit: z.int().min(1).max(100).optional(), yield_time_ms,
});
const pattern = z.string().min(1).max(256).describe("Filename glob like *.go. The path is searched recursively.");
const asyncHint = " If a task_id is returned, call get_task_status then read_task_output for the structured result.";

const tools = [
  ["create_pairing_code", "Generate a one-time six-digit RemoteAgent login code for one computer (controller, host or MCP). Expires in 3 minutes, replaces prior code. Only on explicit request. Full ChatGPT control requires starting MCP on that device.", z.strictObject({})],
  ["revoke_pairing", "Revoke a signed-in device and disconnect MCP and both desktop relays. Local LAN authorizations are separate. Only on explicit request.", z.strictObject({ device: alias })],
  ["set_device_note", "Set a friendly note for an online or offline device. Empty text clears it. The device name stays unchanged.",
    z.strictObject({ device: alias, note: z.string().max(100) })],
  ["list_devices", "List signed_in_devices for all three roles and MCP computers with last_seen (UTC) and offline_seconds. Choose an online device. Commands, files and screenshots require control=true.", z.strictObject({})],
  ["get_system", "Get current CPU, memory, system disk, network rates and available GPU metrics in one request.", target],
  ["get_hardware", "Inspect CPU sensors, model, battery charge, charging state and health." + asyncHint, deferred],
  ["get_disk", "Get capacity and free space of the system drive.", target],
  ["list_disks", "List mounted partitions, filesystem types and byte usage." + asyncHint, deferred],
  ["list_processes", "Find running processes by name or list a page of processes with resource usage." + asyncHint, page],
  ["list_software", "Find installed software from the local cache. Use refresh=true for a background scan." + asyncHint, page.extend({ refresh: z.boolean().optional() })],
  ["take_screenshot", "Capture one display on request. Screen contents may be sensitive. Display 0 is the primary monitor.",
    z.strictObject({ device, display: z.int().nonnegative().optional() })],
  ["read_multiple_files", "Read UTF-8 prefixes of up to 16 files in order. Each has data/next_offset/eof or error. If has_more, submit paths.slice(next_index). Use read_file to continue one file." + asyncHint,
    deferred.extend({ paths: z.array(path).min(1).max(16), max_bytes_per_file: z.int().min(4).max(16384).optional().describe("Default 4096 bytes") })],
  ["directory_tree", "List relative paths recursively. Directories end in /. Default depth 3. Exclude exact names at every depth. Page by next_offset." + asyncHint,
    deferred.extend({ path: path.optional(), depth: z.int().min(1).max(12).optional(), hidden: z.boolean().optional(),
      exclude: z.array(z.string().min(1)).max(32).optional(), offset, limit: z.int().min(1).max(500).optional() })],
  ["edit_file", "Apply up to 16 exact sequential UTF-8 replacements in one file (max 2 MiB). Each old_text must match once. dry_run previews changes without writing. Use before_sha256 as expected_sha256. Never replay uncertain writes." + asyncHint,
    deferred.extend({ path, edits: z.array(z.strictObject({ old_text: z.string().min(1), new_text: z.string() })).min(1).max(16),
      dry_run: z.boolean().optional(), expected_sha256: z.string().regex(/^[0-9a-fA-F]{64}$/).optional() })],
  ["get_file_info", "Get file or directory metadata without reading contents.", z.strictObject({ device, path })],
  ["search_files", "Find files recursively by filename glob. Dotfiles are skipped by default." + asyncHint, search.extend({ pattern })],
  ["grep_files", "Search UTF-8 files up to 2 MiB each using Go regular expressions. Returns matching paths, line numbers and previews." + asyncHint,
    search.extend({ query: z.string().min(1).max(1024), pattern: pattern.optional() })],
  ["read_lines", "Read a UTF-8 text page from a 1-based line number, with long lines shortened. Use read_file for exact bytes." + asyncHint,
    z.strictObject({ device, path, start_line: z.int().positive().optional(), limit: z.int().min(1).max(100).optional(), yield_time_ms })],
  ["download_file", "Download an HTTPS URL to a new file on the device. Reports byte progress, validates optional SHA-256, never overwrites." + asyncHint,
    z.strictObject({ device, path, url: z.string().max(8192).startsWith("https://"), sha256: z.string().regex(/^[a-fA-F0-9]{64}$/).optional(),
      timeout_seconds: z.int().min(1).max(86400).optional() })],
  ["list_files", "List files and folders sorted by name, including byte sizes. Defaults to the host working directory." + asyncHint,
    z.strictObject({ device, path: path.optional(), yield_time_ms, offset, limit: z.int().min(1).max(100).optional() })],
  ["read_file", "Read or download one chunk. Use next_offset until eof. Maximum 16384 bytes for UTF-8 or 65536 for Base64.",
    z.strictObject({ device, path, encoding, offset: byteOffset, length: z.int().min(1).max(65536).optional() })],
  ["write_file", "Create or upload a file in chunks up to 65536 decoded bytes. Existing files require explicit overwrite on the first chunk. Append at next_offset only.",
    z.strictObject({ device, path, encoding, offset: byteOffset, data: z.string().max(87384), total_bytes: z.int().nonnegative().optional().describe("Total decoded file size for progress tracking"), overwrite: z.boolean().optional() })],
  ["manage_file", "Create a directory, move or rename without overwriting, or delete a file or empty directory. Only delete on explicit request.",
    z.strictObject({ device, path, action: z.enum(["mkdir", "move", "delete"]), destination: path.optional().describe("Required only for move") })],
  ["request_admin_pwsh", "On explicit request, propose a PowerShell command for local Windows review (up to 16 lines). On 0.2.6+, select the request in Overview and press A within two minutes. The command runs once after local approval and Windows UAC. Delivery does not prove execution. Verify locally and never retry automatically.",
    z.strictObject({ device, command: z.string().min(1).max(1500).regex(/\S/).refine(s => !s.includes("\0") && s.split("\n").length <= 16) })],
  ["run_command", "Run a command as the host user on explicit request. Windows PowerShell or Linux /bin/sh. Returns task_id. Check get_task_status and read_task_output. Do not retry uncertain starts.",
    z.strictObject({ device, command: z.string().min(1).max(16384).regex(/\S/), dir: path.optional(),
      interactive: z.boolean().optional().describe("Keep stdin open for write_stdin"), tty: z.boolean().optional().describe("Use a pseudoterminal with merged output"), yield_time_ms,
      timeout_seconds: z.int().min(1).max(86400).optional().describe("Default 600 seconds") })],
  ["write_stdin", "Send exact text including any newline to an interactive task, interrupt it, or close its stdin. Use last_input + 1 as input_seq. Never repeat uncertain input.",
    z.strictObject({ device, task_id, input_seq: z.int().positive(), chars: z.string().max(32768).optional(), action: z.enum(["input", "eof", "interrupt"]).optional() })],
  ["get_task_history", "Page through recorded MCP task history including prior host runs. No command text or output is stored here.",
    z.strictObject({ device, offset, limit: z.int().min(1).max(100).optional() })],
  ["stop_task", "Stop a running MCP task on explicit request.", z.strictObject({ device, task_id })],
  ["get_task_status", "Check state, exit code, error or download byte progress. A background tool result is available via read_task_output when exited. Omit task_id to find recent tasks after losing a start response.",
    z.strictObject({ device, task_id: task_id.optional() })],
  ["wait_tasks", "Wait for any (default) or all tasks on one device to finish. Returns ready and states in input order. Timeout never cancels work. Pass only pending IDs on the next any call.",
    target.extend({ task_ids: z.array(task_id).min(1).max(32), mode: z.enum(["any", "all"]).optional(),
      yield_time_ms: z.int().min(0).max(5000).optional().describe("Default 1000 ms, 0 polls immediately") })],
  ["read_task_output", "Default raw returns structured results or chunks paged by next_offset. For commands, use fast_tail (host 0.2.7+) for latest lines without counts, tail for latest lines with counts, summary for failures or errors for diagnostics with context. Re-read raw at a line's offset for details.",
    z.strictObject({ device, task_id, yield_time_ms, max_bytes: z.int().min(4).max(8192).optional().describe("Text budget, default 8192 bytes"),
      offset: offset.describe("Byte offset, initially 0"), mode: z.enum(["raw", "summary", "errors", "tail", "fast_tail"]).optional(),
      filter: z.string().max(512).optional().describe("Go regex on lines before compression. Defaults mode to tail. Use (?i) to ignore case."),
      lines: z.int().min(1).max(200).optional().describe("Compressed line limit, default 40"),
      context_lines: z.int().min(0).max(5).optional().describe("Lines before/after errors, default 2") })],
] as const;

type Reply = { id?: string; result?: Record<string, unknown>; error?: { code: string; message: string } };

async function invoke(devices: DurableObjectNamespace, tool: string, input: Record<string, unknown>) {
  const { device, ...args } = input;
  let reply: Reply;
  try {
    const hub = devices.getByName("personal");
    let response: Response;
    switch (tool) {
      case "create_pairing_code":
        response = await hub.fetch("https://hub.invalid/issue", { method: "POST" });
        break;
      case "revoke_pairing":
        response = await hub.fetch("https://hub.invalid/revoke", { method: "POST", headers: { "X-RA-Name": String(device) } });
        break;
      case "set_device_note":
        response = await hub.fetch("https://hub.invalid/note", { method: "POST", headers: { "X-RA-Name": String(device) }, body: String(args.note) });
        break;
      case "list_devices":
        response = await hub.fetch("https://hub.invalid/devices");
        break;
      default:
        response = await hub.fetch("https://hub.invalid/call", {
          method: "POST", body: JSON.stringify({ device, tool, arguments: args }),
        });
    }
    if (!response.ok) throw new Error("DeviceHub unavailable");
    reply = await response.json<Reply>();
  } catch {
    // A reset can happen after the device accepted a start. Never replay it.
    reply = { error: lostReply(tool, "设备服务暂时不可用") };
  }
  if (tool === "take_screenshot" && !reply.error) {
    const { data, mime_type, ...metadata } = reply.result ?? {};
    if (typeof data === "string" && data && mime_type === "image/jpeg") {
      const result = { ...metadata, device, request_id: reply.id, mime_type };
      return {
        content: [
          { type: "image" as const, mimeType: mime_type, data },
          { type: "text" as const, text: JSON.stringify(result) },
        ],
        structuredContent: result,
      };
    }
    reply.error = { code: "failed", message: "设备未返回有效的截图" };
  }
  const result = { ...reply.result, device, request_id: reply.id, error: reply.error };
  return {
    content: [{ type: "text" as const, text: JSON.stringify(result) }],
    ...(reply.error ? { isError: true } : { structuredContent: result }),
  };
}

function server(devices: DurableObjectNamespace) {
  const mcp = new McpServer({ name: "remoteagent", version: "1.2.0" });
  for (const [name, description, inputSchema] of tools) {
    const write = writes.has(name) || name === "set_device_note" || name === "create_pairing_code" || name === "revoke_pairing";
    mcp.registerTool(name, {
      description, inputSchema,
      annotations: { readOnlyHint: !write, destructiveHint: write, idempotentHint: !write, openWorldHint: write },
    }, (args: Record<string, unknown>) => invoke(devices, name, args));
  }
  return mcp;
}

export async function mcpRequest(request: Request, team: string, audience: string,
                                 devices: DurableObjectNamespace, ctx: ExecutionContext) {
  if (!await authenticated(request, team, audience)) {
    return new Response(null, { status: 401, headers: { "Cache-Control": "no-store" } });
  }
  const handler = createMcpHandler(() => server(devices), { corsOptions: false });
  return handler(request, {}, ctx);
}
