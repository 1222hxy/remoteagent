package host

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

// Interactive requests and background work have independent deadlines.
// Do not give a goroutine the transport context: disconnects only stop polling.
func (h *Engine) dispatchMCP(ctx context.Context, id, tool string, a mcpArgs) p.Response {
	switch tool {
	case "download_file":
		return h.download(ctx, id, a)
	case "list_software":
		return h.softwarePage(ctx, id, a)
	case "list_disks", "get_hardware", "list_processes", "search_files", "grep_files", "read_lines", "list_files", "read_multiple_files", "directory_tree", "edit_file":
		wait := 1000
		if !a.take("yield_time_ms", &wait) || wait < 0 || wait > 5000 {
			return p.Fail(p.Invalid, "等待时长应为 0 到 5000 毫秒")
		}
		return h.submit(ctx, id, tool, a, wait, 2*time.Minute, func(bg context.Context, _ func(int64, int64)) p.Response {
			return h.mcpTool(bg, id, tool, a)
		})
	default:
		return h.mcpTool(ctx, id, tool, a)
	}
}

func (h *Engine) submit(ctx context.Context, id, tool string, a mcpArgs, wait int, timeout time.Duration, work session.Work) p.Response {
	args, err := json.Marshal(a)
	if err != nil {
		return p.Fail(p.Invalid, "无法解析任务参数")
	}
	q := p.Request{Op: "start", Name: tool, RequestID: id, Input: args}
	launch := h.withReceipt(ctx, mcpOwner, q, func() p.Response {
		r := h.jobs.Submit(ctx, mcpOwner, tool, timeout, func(bg context.Context, progress func(int64, int64)) p.Response {
			result := work(bg, progress)
			if len(result.Data) > mcpFrameLimit-4096 {
				return p.Fail(p.Failure, "结果过大，请缩小范围或降低 limit")
			}
			return result
		})
		h.track(id, r)
		return r
	})
	if launch.Error != nil {
		return launch
	}
	if wait > 0 {
		reply := h.jobs.Do(ctx, mcpOwner, p.Request{Op: "read", ID: launch.TaskID, WaitMS: wait})
		if reply.Error != nil {
			return reply
		}
		if reply.Done() {
			if reply.ToolError != nil {
				return p.Response{Error: reply.ToolError}
			}
			if reply.Data != nil {
				return p.Response{Data: reply.Data}
			}
			return p.OK(reply.Status)
		}
	}
	return p.OK(launch.Status)
}

type scanFlight struct {
	done   chan struct{}
	result p.Response
}
type softwareCache struct {
	mu      sync.Mutex
	data    json.RawMessage
	updated time.Time
	flight  *scanFlight
}

func (c *softwareCache) load(ctx context.Context) p.Response {
	c.mu.Lock()
	if current := c.flight; current != nil {
		c.mu.Unlock()
		select {
		case <-current.done:
			return current.result
		case <-ctx.Done():
			return fileError(ctx.Err())
		}
	}
	current := &scanFlight{done: make(chan struct{})}
	c.flight = current
	c.mu.Unlock()
	current.result = runTools(ctx, p.Request{Name: "software", Action: "list"})
	c.mu.Lock()
	if current.result.Error == nil {
		c.data = current.result.Data
		c.updated = time.Now()
	}
	c.flight = nil
	close(current.done)
	c.mu.Unlock()
	return current.result
}

func (h *Engine) softwarePage(ctx context.Context, id string, a mcpArgs) p.Response {
	var offset int
	var query string
	var refresh bool
	limit, wait := 30, 500
	if !a.take("query", &query) || !a.take("offset", &offset) || !a.take("limit", &limit) || !a.take("refresh", &refresh) || !a.take("yield_time_ms", &wait) || len(a) != 0 || offset < 0 || limit < 1 || limit > 100 || wait < 0 || wait > 5000 {
		return p.Fail(p.Invalid, "无效的软件查询参数")
	}
	query = strings.ToLower(query)
	c := &h.software
	c.mu.Lock()
	data, updated := c.data, c.updated
	c.mu.Unlock()
	age := time.Since(updated)
	page := func(data json.RawMessage) p.Response { return inventoryPage("software", data, query, offset, limit) }
	if !refresh && data != nil && age < 2*time.Minute {
		return page(data)
	}
	if refresh || data != nil {
		wait = 0
	}
	params, _ := json.Marshal([]any{query, offset, limit, refresh})
	r := h.submit(ctx, id, "list_software", mcpArgs{"page": params}, wait, time.Minute, func(bg context.Context, _ func(int64, int64)) p.Response {
		scan := c.load(bg)
		if scan.Error != nil {
			return scan
		}
		return page(scan.Data)
	})
	if refresh || data == nil {
		return r
	}
	// Preserve a useful old page while a single shared scan refreshes the cache.
	stale := page(data)
	if stale.Error != nil {
		return stale
	}
	var result map[string]any
	if json.Unmarshal(stale.Data, &result) != nil {
		return stale
	}
	result["cache_age_seconds"] = int64(age.Seconds())
	if r.Error != nil {
		result["refresh_error"] = r.Error
	} else {
		var status p.Status
		if json.Unmarshal(r.Data, &status) == nil {
			result["refresh_task_id"] = status.TaskID
		}
	}
	return p.OK(result)
}

func (h *Engine) writeStdin(ctx context.Context, id string, a mcpArgs) p.Response {
	q := p.Request{Op: "input", RequestID: id}
	var chars string
	if !a.take("task_id", &q.ID) || !validMCPID(q.ID) || !a.take("input_seq", &q.Seq) || q.Seq == 0 || !a.take("chars", &chars) || len(chars) > p.MaxInput || !a.take("action", &q.Op) || len(a) != 0 {
		return p.Fail(p.Invalid, "终端输入需要任务编号和递增的 input_seq")
	}
	switch q.Op {
	case "input":
		if chars == "" {
			return p.Fail(p.Invalid, "请输入 chars")
		}
		q.Input = []byte(chars)
	case "interrupt", "eof":
		if chars != "" {
			return p.Fail(p.Invalid, "控制操作不能携带文本")
		}
	default:
		return p.Fail(p.Invalid, "无效的终端操作")
	}
	return h.changeTask(ctx, q)
}
