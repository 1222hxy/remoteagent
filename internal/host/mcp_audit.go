package host

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	p "remoteagent/internal/protocol"
)

// The durable record intentionally excludes user arguments, command strings,
// terminal input/output, URLs, paths and device credentials.
type auditEntry struct {
	At         string `json:"at"`
	Tool       string `json:"tool"`
	RequestID  string `json:"request_id"`
	TaskID     string `json:"task_id,omitempty"`
	State      string `json:"state"`
	Code       p.Code `json:"code,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

type auditLog struct {
	mu     sync.Mutex
	path   string
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

func (h *Engine) EnableAudit(dir string) {
	ctx, cancel := context.WithCancel(context.Background())
	h.audit = &auditLog{path: filepath.Join(dir, "mcp-audit.jsonl"), ctx: ctx, cancel: cancel}
}

func (l *auditLog) close() {
	timer := time.AfterFunc(time.Second, l.cancel)
	defer timer.Stop()
	l.wg.Wait()
	l.cancel()
}

func (l *auditLog) recordCall(id, tool string, data json.RawMessage, fault *p.Fault) {
	e := auditEntry{Tool: tool[:min(len(tool), 64)], RequestID: id, State: "ok"}
	if fault != nil {
		e.Code = fault.Code
		e.State = "error"
	} else if len(data) < 4096 {
		var ref struct {
			ID string `json:"task_id"`
		}
		if json.Unmarshal(data, &ref) == nil && validMCPID(ref.ID) {
			e.TaskID = ref.ID
		}
	}
	l.record(e)
}

func (l *auditLog) record(e auditEntry) {
	e.At = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.append(append(line, '\n')); err != nil {
		fmt.Fprintf(os.Stderr, "写入 MCP 审计日志失败：%v\n", err)
	}
}

func (l *auditLog) append(line []byte) error {
	if st, err := os.Lstat(l.path); err == nil {
		if !st.Mode().IsRegular() {
			return errors.New("审计日志路径不是普通文件")
		}
		if st.Size() >= 2<<20 {
			if err := os.Rename(l.path, l.path+".1"); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(line)
	return errors.Join(err, f.Close())
}

func (h *Engine) track(requestID string, r p.Response) {
	if h.audit == nil || r.Status == nil || r.TaskID == "" {
		return
	}
	l := h.audit
	entry := auditEntry{Tool: r.Tool, RequestID: requestID, TaskID: r.TaskID, State: "running"}
	l.record(entry)
	l.wg.Go(func() {
		s, ok := h.jobs.Await(l.ctx, mcpOwner, entry.TaskID)
		if !ok {
			return
		}
		entry.State = s.State
		entry.ExitCode = s.ExitCode
		if s.ToolError != nil {
			entry.Code = s.ToolError.Code
		}
		if start, err := time.Parse(time.RFC3339Nano, s.Started); err == nil {
			entry.DurationMS = time.Since(start).Milliseconds()
		}
		l.record(entry)
	})
}

func (h *Engine) taskHistory(a mcpArgs) p.Response {
	var offset int
	limit := 20
	if !a.take("offset", &offset) || offset < 0 || !a.take("limit", &limit) || limit < 1 || limit > 100 || len(a) != 0 {
		return p.Fail(p.Invalid, "无效的历史分页参数")
	}
	l := h.audit
	if l == nil {
		return p.Fail(p.Unsupported, "未启用本地任务记录")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	latest := map[string]auditEntry{}
	for _, path := range []string{l.path + ".1", l.path} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fileError(err)
		}
		if !info.Mode().IsRegular() || info.Size() > 3<<20 {
			return p.Fail(p.Failure, "审计日志格式无效")
		}
		f, err := os.Open(path)
		if err != nil {
			return fileError(err)
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			var e auditEntry
			if json.Unmarshal(scanner.Bytes(), &e) == nil && validMCPID(e.TaskID) && e.State != "ok" && e.State != "error" {
				latest[e.TaskID] = e
			}
		}
		f.Close()
		if err := scanner.Err(); err != nil {
			return fileError(err)
		}
	}
	rows := make([]auditEntry, 0, len(latest))
	for _, e := range latest {
		if e.State == "running" && !h.jobs.Has(e.TaskID) {
			e.State = "unknown"
		}
		rows = append(rows, e)
	}
	slices.SortFunc(rows, func(a, b auditEntry) int {
		ta, _ := time.Parse(time.RFC3339Nano, a.At)
		tb, _ := time.Parse(time.RFC3339Nano, b.At)
		return tb.Compare(ta)
	})
	start := min(offset, len(rows))
	end := min(start+limit, len(rows))
	return p.OK(map[string]any{"tasks": rows[start:end], "total": len(rows), "next_offset": end, "has_more": end < len(rows)})
}
