package host

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

// Activity holds bounded, redacted previews for the local console only.
type Activity struct {
	RequestID, Input, Result, ErrorDetail string
	ResultBytes                           int
	Progress                              *p.Progress
	Seq                                   uint64
	Tool, Detail, TaskID                  string
	Started, Ended                        time.Time
	Failure                               string
	ExitCode                              *int
	Output                                string
	Offset                                int64
}

type ActivitySource func() []Activity

type activityLog struct {
	mu   sync.Mutex
	jobs *session.Manager
	seq  uint64
	rows []*Activity
}

// WatchMCP is installed before starting the device connection.
func (h *Engine) WatchMCP() ActivitySource {
	h.activity = &activityLog{jobs: h.jobs}
	return h.activity.snapshot
}

func (l *activityLog) begin(id, tool string, args mcpArgs) *Activity {
	field := func(name string) string {
		var v string
		_ = json.Unmarshal(args[name], &v)
		return v
	}
	a := &Activity{RequestID: id, Tool: tool[:min(64, len(tool))], Started: time.Now()}
	a.Input = activityJSON(map[string]any{"id": id, "tool": a.Tool, "arguments": args})
	switch tool {
	case "take_screenshot":
		a.Detail = "Display 0"
		if display := string(args["display"]); len(display) > 0 && len(display) < 10 {
			a.Detail = "Display " + display
		}
	case "run_command", "request_admin_pwsh":
		a.Detail = field("command")
	case "manage_file":
		a.Detail = field("action") + " " + field("path")
		if dst := field("destination"); dst != "" {
			a.Detail += " -> " + dst
		}
	case "list_files", "read_file", "write_file", "get_file_info", "grep_files", "search_files", "read_lines", "download_file", "directory_tree", "edit_file":
		a.Detail = field("path")
	case "list_processes", "list_software":
		a.Detail = field("query")
	case "get_task_status", "read_task_output", "stop_task", "write_stdin":
		if id := field("task_id"); validMCPID(id) {
			a.Detail = "#" + id[:8]
		}
	}
	if tool == "request_admin_pwsh" {
		// Successful requests must have an exact, unmodified local review.
		a.Detail = RedactActivity(a.Detail)
	} else {
		a.Detail = RedactActivity(strings.TrimSpace(a.Detail))
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	a.Seq = l.seq
	if len(l.rows) >= 64 {
		// Evict the oldest completed entry first, not a still-running command.
		i := len(l.rows) - 1
		for i > 0 && l.rows[i].Ended.IsZero() {
			i--
		}
		l.rows = append(l.rows[:i], l.rows[i+1:]...)
	}
	l.rows = append(l.rows, nil)
	copy(l.rows[1:], l.rows)
	l.rows[0] = a
	return a
}

func submitsWork(tool string) bool {
	switch tool {
	case "run_command", "download_file", "list_software", "list_disks", "get_hardware", "list_processes", "search_files", "grep_files", "read_lines", "list_files", "read_multiple_files", "directory_tree", "edit_file":
		return true
	}
	return false
}

func (l *activityLog) finish(a *Activity, data json.RawMessage, fault *p.Fault) {
	result := resultPreview(a.Tool, data)
	l.mu.Lock()
	defer l.mu.Unlock()
	a.Result, a.ResultBytes = result, len(data)
	if fault != nil {
		a.Failure = string(fault.Code)
		a.ErrorDetail = RedactActivity(fault.Message + " " + fault.Hint)
	} else if submitsWork(a.Tool) {
		var status struct {
			TaskID    string `json:"task_id"`
			RefreshID string `json:"refresh_task_id"`
		}
		if json.Unmarshal(data, &status) == nil {
			if status.TaskID == "" {
				status.TaskID = status.RefreshID
			}
			if validMCPID(status.TaskID) {
				a.TaskID = status.TaskID
				return
			}
		}
		if a.Tool == "run_command" {
			a.Failure = "unknown"
		}
	}
	a.Ended = time.Now()
}

func (l *activityLog) snapshot() []Activity {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows := make([]Activity, len(l.rows))
	for i, a := range l.rows {
		if a.TaskID != "" && a.Ended.IsZero() {
			s, ended, tail, result, ok := l.jobs.Preview(mcpOwner, a.TaskID, a.Offset)
			if !ok {
				a.Failure = "expired"
				a.Ended = time.Now()
			} else {
				a.Progress = s.Progress
				if s.EndOffset != a.Offset {
					a.Output = RedactActivity(tail)
					a.Offset = s.EndOffset
				}
				if s.Done() {
					a.Ended = ended
					if a.Tool == "run_command" {
						a.ExitCode = s.ExitCode
					}
					if len(result) > 0 {
						a.Result, a.ResultBytes = resultPreview(a.Tool, result), len(result)
					}
					if s.State != "exited" || s.ExitCode == nil || *s.ExitCode != 0 {
						a.Failure = s.State
						a.ErrorDetail = RedactActivity(s.Reason)
						if s.ToolError != nil {
							a.Failure = string(s.ToolError.Code)
							a.ErrorDetail = RedactActivity(s.ToolError.Message)
						}
					}
				}
			}
		}
		rows[i] = *a
	}
	return rows
}
