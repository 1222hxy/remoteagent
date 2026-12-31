package host

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

// A CLI owner is a fingerprint, so it cannot collide with this owner. The
// same job manager enforces process limits, retention and stop on host exit.
const (
	mcpOwner      = "mcp"
	mcpFrameLimit = 128 << 10
)

type mcpArgs map[string]json.RawMessage

// take consumes an optional field, preserving its default when omitted.
// A null, wrong type or any unconsumed key invalidates the entire request.
func (a mcpArgs) take(key string, dst any) bool {
	v, ok := a[key]
	if !ok {
		return true
	}
	delete(a, key)
	return string(v) != "null" && json.Unmarshal(v, dst) == nil
}

func validMCPID(id string) bool {
	return p.ValidID(id) && id == strings.ToLower(id)
}

// MCP accepts only the device-side subset of tools. Never decode a cloud
// message directly into a CLI or session request.
func (h *Engine) MCP(ctx context.Context, control bool, request []byte) []byte {
	var q struct {
		ID        string  `json:"id"`
		Tool      string  `json:"tool"`
		Arguments mcpArgs `json:"arguments"`
	}
	var resp p.Response
	var item *Activity
	if len(request) > mcpFrameLimit || !utf8.Valid(request) || store.Decode(request, &q) != nil || !validMCPID(q.ID) || q.Arguments == nil {
		resp = p.Fail(p.Invalid, "无效的设备请求")
	} else if ctx.Err() != nil {
		resp = p.Fail(p.Unreachable, "设备连接已关闭")
	} else if !control {
		resp = p.Fail(p.Denied, "设备未授权控制，请重新连接")
	} else {
		if h.activity != nil {
			item = h.activity.begin(q.ID, q.Tool, q.Arguments)
		}
		resp = h.dispatchMCP(ctx, q.ID, q.Tool, q.Arguments)
	}
	if !validMCPID(q.ID) {
		q.ID = ""
	}
	out := struct {
		ID     string          `json:"id"`
		Result json.RawMessage `json:"result,omitempty"`
		Error  *p.Fault        `json:"error,omitempty"`
	}{q.ID, resp.Data, resp.Error}
	b, err := json.Marshal(out)
	limit := mcpFrameLimit
	if q.Tool == "take_screenshot" {
		limit = 2 << 20
	}
	if err != nil || len(b) > limit {
		out.Result = nil
		out.Error = p.Fail(p.Failure, "设备结果超过大小限制，请缩小查询范围").Error
		b, _ = json.Marshal(out)
	}
	if h.audit != nil && q.ID != "" {
		h.audit.recordCall(q.ID, q.Tool, out.Result, out.Error)
	}
	if item != nil {
		h.activity.finish(item, out.Result, out.Error)
	}
	return b
}

func (h *Engine) mcpTool(ctx context.Context, id, tool string, a mcpArgs) p.Response {
	switch tool {
	case "request_admin_pwsh":
		var command string
		if !a.take("command", &command) || len(a) != 0 || strings.TrimSpace(command) == "" ||
			!reviewablePowerShell(command) {
			return p.Fail(p.Invalid, "请提供可完整核对的命令，限 1500 字符、16 行，不能包含脱敏内容或不可见控制字符")
		}
		if runtime.GOOS != "windows" || h.activity == nil {
			return p.Fail(p.Unsupported, "请在 Windows 上使用 RemoteAgent 被控端交互界面")
		}
		// The activity log holds a preview. No task, stdin or remote approval
		// handle is created for an administrator console.
		return p.OK(map[string]any{
			"state": "local_action_required", "executed": false,
			"message": "请用户在被控电脑两分钟内选中请求，在概览按 A 核对并批准。通过 Windows UAC 后自动执行一次。当前仅已送达，执行结果请在本机核实。",
		})
	case "wait_tasks":
		return h.waitTasks(ctx, a)
	case "read_multiple_files":
		return readMultiple(ctx, a)
	case "directory_tree":
		return directoryTree(ctx, a)
	case "edit_file":
		return h.editFile(ctx, a)
	case "write_stdin":
		return h.writeStdin(ctx, id, a)
	case "get_task_history":
		return h.taskHistory(a)
	case "list_disks":
		if len(a) == 0 {
			return runTools(ctx, p.Request{Name: "disk", Action: "list"})
		}
	case "get_system", "get_hardware", "get_disk":
		if len(a) == 0 {
			return runTools(ctx, p.Request{Name: strings.TrimPrefix(tool, "get_")})
		}
	case "list_processes":
		var offset int
		var query string
		limit := 30
		if a.take("query", &query) && a.take("offset", &offset) && a.take("limit", &limit) &&
			len(a) == 0 && offset >= 0 && limit >= 1 && limit <= 100 {
			module := "process"
			r := runTools(ctx, p.Request{Name: module, Action: "list"})
			if r.Error != nil {
				return r
			}
			return inventoryPage(module, r.Data, strings.ToLower(query), offset, limit)
		}
	case "search_files", "grep_files", "get_file_info", "read_lines":
		return inspectFiles(ctx, tool, a)
	case "take_screenshot", "list_files", "read_file", "write_file", "manage_file", "run_command", "stop_task":
		switch tool {
		case "take_screenshot":
			return captureScreen(ctx, a)
		case "list_files", "read_file", "write_file", "manage_file":
			return h.fileTool(ctx, id, tool, a)
		case "run_command":
			return h.runCommand(ctx, id, a)
		case "stop_task":
			q := p.Request{Op: "kill", RequestID: id}
			if !a.take("task_id", &q.ID) || !validMCPID(q.ID) || len(a) != 0 {
				return p.Fail(p.Invalid, "无效的任务编号")
			}
			return h.changeTask(ctx, q)
		}
	case "get_task_status", "read_task_output":
		if tool == "get_task_status" && len(a) == 0 {
			return h.mcpTaskList(ctx)
		}
		maxBytes := 8192
		q := p.Request{Op: "status"}
		if !a.take("task_id", &q.ID) || !validMCPID(q.ID) {
			break
		}
		if tool == "read_task_output" {
			q.Op = "read"
			if !a.take("max_bytes", &maxBytes) || maxBytes < 4 || maxBytes > 8192 || !a.take("offset", &q.Offset) || q.Offset < 0 || !a.take("yield_time_ms", &q.WaitMS) || q.WaitMS < 0 || q.WaitMS > 5000 {
				break
			}
			mode := "raw"
			if a["filter"] != nil {
				mode = "tail"
			}
			if !a.take("mode", &mode) {
				break
			}
			if mode != "raw" {
				return h.compactOutput(ctx, q, a, mode, maxBytes)
			}
		}
		if len(a) == 0 {
			return taskOutput(h.jobs.Do(ctx, mcpOwner, q), q.Op == "read", maxBytes)
		}
	default:
		return p.Fail(p.Unsupported, "设备不支持该 MCP 工具")
	}
	return p.Fail(p.Invalid, "无效的工具参数")
}

func (h *Engine) runCommand(ctx context.Context, id string, a mcpArgs) p.Response {
	var command, dir string
	timeout := 600
	var interactive, tty bool
	var wait int
	if !a.take("interactive", &interactive) || !a.take("tty", &tty) || !a.take("yield_time_ms", &wait) || wait < 0 || wait > 5000 {
		return p.Fail(p.Invalid, "无效的输入模式或等待时长")
	}
	if !a.take("command", &command) || !a.take("dir", &dir) || !a.take("timeout_seconds", &timeout) || len(a) != 0 ||
		strings.TrimSpace(command) == "" || len(command) > 16384 || strings.ContainsRune(command, 0) || (dir != "" && !validPath(dir)) || timeout < 1 || timeout > 86400 {
		return p.Fail(p.Invalid, "命令、工作目录或超时参数无效")
	}
	args := []string{"/bin/sh", "-c", command}
	if runtime.GOOS == "windows" {
		args = []string{"powershell.exe", "-NoProfile"}
		if !interactive && !tty {
			args = append(args, "-NonInteractive")
		}
		args = append(args, "-Command", "[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); "+command)
	}
	q := p.Request{Op: "start", RequestID: id, Args: args, Dir: dir, TimeoutMS: int64(timeout) * time.Second.Milliseconds(), CloseStdin: !interactive && !tty, PTY: tty, Name: "run_command", WaitMS: wait}
	start := h.changeTask(ctx, q)
	if wait == 0 || start.Error != nil {
		return start
	}
	var status p.Status
	if json.Unmarshal(start.Data, &status) != nil || !validMCPID(status.TaskID) {
		return start
	}
	return mcpTaskResult(h.jobs.Do(ctx, mcpOwner, p.Request{Op: "read", ID: status.TaskID, WaitMS: wait}), true)
}

func (h *Engine) changeTask(ctx context.Context, q p.Request) p.Response {
	result := h.withReceipt(ctx, mcpOwner, q, func() p.Response {
		r := h.jobs.Do(ctx, mcpOwner, q)
		if q.Op == "start" {
			h.track(q.RequestID, r)
		}
		return r
	})
	return mcpTaskResult(result, false)
}

func inventoryPage(module string, data json.RawMessage, query string, offset, limit int) p.Response {
	rows := make([]any, 0, limit)
	var total, skipped int
	var partial bool
	add := func(name string, row any) {
		if query != "" && !strings.Contains(strings.ToLower(name), query) {
			return
		}
		if total >= offset && len(rows) < limit {
			rows = append(rows, row)
		}
		total++
	}
	key := "processes"
	if module == "software" {
		key = "lines"
		var output string
		if json.Unmarshal(data, &output) != nil {
			return p.Fail(p.Failure, "无法解析软件列表")
		}
		output, partial = strings.CutSuffix(output, "\n[truncated]")
		for line := range strings.SplitSeq(output, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				add(line, line)
			}
		}
	} else {
		var output struct {
			Processes []map[string]any `json:"processes"`
			Partial   bool             `json:"partial"`
			Skipped   int              `json:"skipped"`
		}
		if json.Unmarshal(data, &output) != nil {
			return p.Fail(p.Failure, "无法解析进程列表")
		}
		partial, skipped = output.Partial, output.Skipped
		for _, row := range output.Processes {
			name, _ := row["name"].(string)
			add(name, row)
		}
	}
	next := offset + len(rows)
	return p.OK(map[string]any{key: rows, "total": total, "skipped": skipped, "partial": partial,
		"offset": offset, "next_offset": next, "has_more": next < total})
}

func (h *Engine) mcpTaskList(ctx context.Context) p.Response {
	r := h.jobs.Do(ctx, mcpOwner, p.Request{Op: "list"})
	if r.Error != nil {
		return r
	}
	type summary struct {
		TaskID    string      `json:"task_id"`
		Tool      string      `json:"tool,omitempty"`
		State     string      `json:"state"`
		Started   string      `json:"started"`
		Reason    string      `json:"reason,omitempty"`
		ExitCode  *int        `json:"exit_code,omitempty"`
		Progress  *p.Progress `json:"progress,omitempty"`
		ToolError *p.Fault    `json:"tool_error,omitempty"`
		RequestID string      `json:"request_id,omitempty"`
	}
	var tasks []summary
	if json.Unmarshal(r.Data, &tasks) != nil {
		return p.Fail(p.Failure, "无法解析任务状态")
	}
	// Prefer recent jobs when history grows beyond one MCP response.
	total := len(tasks)
	tasks = tasks[max(0, total-100):]
	byID := make(map[string]*summary, len(tasks))
	for i := range tasks {
		byID[tasks[i].TaskID] = &tasks[i]
		if f := tasks[i].ToolError; f != nil && len(f.Message) > 256 {
			f.Message = f.Message[:256] + "…"
		}
		if len(tasks[i].Reason) > 256 {
			tasks[i].Reason = tasks[i].Reason[:256] + "…"
		}
	}
	// A launch response may have been lost during a reconnect. Pair the
	// original request ID with its task, without copying argv to the cloud.
	h.mu.Lock()
	for key, receipt := range h.receipts {
		if t := byID[receipt.jobID]; t != nil && strings.HasPrefix(key, mcpOwner+":") {
			t.RequestID = strings.TrimPrefix(key, mcpOwner+":")
		}
	}
	h.mu.Unlock()
	return p.OK(map[string]any{"tasks": tasks, "total": total, "partial": total > len(tasks)})
}

func mcpTaskResult(r p.Response, read bool) p.Response { return taskOutput(r, read, 8192) }

func taskOutput(r p.Response, read bool, remaining int) p.Response {
	if r.Error != nil {
		return r
	}
	if !read {
		return p.OK(r.Status)
	}
	if r.Status.ToolError != nil {
		return p.Response{Error: r.Status.ToolError}
	}
	if r.Data != nil {
		return p.OK(struct {
			*p.Status
			Result json.RawMessage `json:"result"`
		}{r.Status, r.Data})
	}
	// Expose only text to the model, not the CLI's duplicate base64 bytes.
	// next_offset is still measured in bytes of the original combined log.
	type chunk struct {
		Stream string `json:"stream"`
		Text   string `json:"text"`
	}
	s := *r.Status
	chunks := make([]chunk, 0, len(s.Chunks))
	for _, c := range s.Chunks {
		s.NextOffset -= int64(len(c.Data))
	}
	for _, c := range s.Chunks {
		n := min(remaining, len(c.Data))
		if n < len(c.Data) && !utf8.RuneStart(c.Data[n]) {
			// Avoid cutting a multi-byte rune. Still make progress for
			// malformed output such as a sequence of continuation bytes.
			start := n - 1
			for start > 0 && n-start < utf8.UTFMax && !utf8.RuneStart(c.Data[start]) {
				start--
			}
			if _, size := utf8.DecodeRune(c.Data[start:]); start+size > n {
				n = start
			}
		}
		if n > 0 {
			chunks = append(chunks, chunk{c.Stream, string(c.Data[:n])})
			s.NextOffset += int64(n)
			remaining -= n
		}
		if n < len(c.Data) || remaining == 0 {
			break
		}
	}
	s.Chunks = nil
	return p.OK(struct {
		*p.Status
		Chunks []chunk `json:"chunks"`
	}{&s, chunks})
}

func reviewablePowerShell(command string) bool {
	if utf8.RuneCountInString(command) > 1500 || strings.Count(command, "\n") >= 16 || RedactActivity(command) != command {
		return false
	}
	for _, r := range strings.ReplaceAll(command, "\r\n", "\n") {
		if r != '\n' && !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
