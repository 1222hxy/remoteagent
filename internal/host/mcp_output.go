package host

import (
	"bytes"
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	p "remoteagent/internal/protocol"
)

func (h *Engine) waitTasks(ctx context.Context, a mcpArgs) p.Response {
	var ids []string
	mode, wait := "any", 1000
	if !a.take("task_ids", &ids) || !a.take("mode", &mode) || (mode != "any" && mode != "all") || !a.take("yield_time_ms", &wait) || len(a) != 0 {
		return p.Fail(p.Invalid, "请指定任务编号数组和 any 或 all")
	}
	for _, id := range ids {
		if !validMCPID(id) {
			return p.Fail(p.Invalid, "无效的任务编号")
		}
	}
	tasks, fault := h.jobs.WaitTasks(ctx, mcpOwner, ids, mode == "all", wait)
	if fault != nil {
		return p.Response{Error: fault}
	}
	completed := 0
	rows := make([]map[string]any, 0, len(tasks))
	for _, s := range tasks {
		if s.Done() {
			completed++
		}
		row := map[string]any{"task_id": s.TaskID, "state": s.State, "tool": s.Tool}
		if s.ExitCode != nil {
			row["exit_code"] = *s.ExitCode
		}
		if s.Progress != nil {
			row["progress"] = s.Progress
		}
		if s.ToolError != nil {
			row["error_code"] = s.ToolError.Code
		}
		rows = append(rows, row)
	}
	ready := completed == len(tasks) || (mode == "any" && completed > 0)
	return p.OK(map[string]any{"tasks": rows, "completed": completed, "ready": ready, "timed_out": !ready && wait > 0})
}

var errorLine = regexp.MustCompile(`(?i)\b(errors?|fatal|panic|fail(ed|ure|ures)?|exception|traceback|assertionerror|[a-z]+exception|[a-z]+error)\b|^not ok\b|^✖|错误|失败|异常`)
var zeroErrors = regexp.MustCompile(`(?i)\b(?:0 (?:errors?|failed|failures?)|(?:errors?|fail(?:ed)?|failures?)\s*[:=]?\s*0|no errors?)\b`)
var passedLine = regexp.MustCompile(`(?i)^(?:--- PASS:|PASS\s+\S|ok\s+\S|✓|✔)`)

type logLine struct {
	Offset int64  `json:"offset"`
	Text   string `json:"text"`
	Repeat int    `json:"repeat,omitempty"`
	last   int
}

type logSummary struct {
	Mode      string    `json:"mode"`
	Total     int       `json:"total_lines"`
	Matched   int       `json:"matched_lines"`
	Errors    int       `json:"error_lines"`
	Passed    int       `json:"pass_lines,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
	Lines     []logLine `json:"lines"`
}

func (h *Engine) compactOutput(ctx context.Context, q p.Request, a mcpArgs, mode string, budget int) p.Response {
	var filter string
	limit, around := 40, 2
	if (mode != "errors" && mode != "summary" && mode != "tail" && mode != "fast_tail") || !a.take("filter", &filter) || len(filter) > 512 ||
		!a.take("lines", &limit) || limit < 1 || limit > 200 || !a.take("context_lines", &around) || around < 0 || around > 5 || len(a) != 0 {
		return p.Fail(p.Invalid, "输出模式应为 raw、summary、errors、tail 或 fast_tail，行数 1 到 200，上下文 0 到 5 行")
	}
	var re *regexp.Regexp
	if filter != "" {
		var err error
		re, err = regexp.Compile(filter)
		if err != nil {
			return p.Fail(p.Invalid, "filter 不是有效的 Go 正则表达式")
		}
	}
	if mode == "fast_tail" {
		for size := int64(32 << 10); ; size = 0 {
			r, data := h.jobs.LogSuffix(ctx, mcpOwner, q, size)
			if r.Error != nil {
				return r
			}
			start := r.EndOffset - int64(len(data))
			view, enough := fastTail(ctx, data, start, re, limit, budget)
			if ctx.Err() != nil {
				return fileError(ctx.Err())
			}
			// A sparse filter, long line or repeated group may cross the
			// suffix boundary. Retry once on a complete, consistent window.
			if !enough && start > max(q.Offset, r.FirstOffset) {
				continue
			}
			return p.OK(struct {
				*p.Status
				tailView
			}{r.Status, view})
		}
	}
	r, data := h.jobs.LogWindow(ctx, mcpOwner, q)
	if r.Error != nil {
		return r
	}
	start := r.EndOffset - int64(len(data))
	view := summarizeLog(ctx, data, start, mode, re, limit, around, budget)
	if ctx.Err() != nil {
		return fileError(ctx.Err())
	}
	return p.OK(struct {
		*p.Status
		logSummary
	}{r.Status, view})
}

// A reverse scan can stop after the first omitted group. Don't report
// whole-window counts for a view that may only have visited a few lines.
type tailView struct {
	Mode      string    `json:"mode"`
	Truncated bool      `json:"truncated,omitempty"`
	Lines     []logLine `json:"lines"`
}

func fastTail(ctx context.Context, data []byte, start int64, filter *regexp.Regexp, limit, budget int) (tailView, bool) {
	out := tailView{Mode: "fast_tail", Lines: make([]logLine, 0, limit)}
	adjacent := false
	for len(data) > 0 && ctx.Err() == nil {
		end := len(data)
		if data[end-1] == '\n' {
			end--
		}
		i := bytes.LastIndexByte(data[:end], '\n') + 1
		text := cleanLogLine(string(data[i:end]))
		data = data[:i]
		if filter != nil && !filter.MatchString(text) {
			adjacent = false
			continue
		}
		n := len(out.Lines)
		if adjacent && out.Lines[n-1].Text == text {
			prev := &out.Lines[n-1]
			prev.Offset = start + int64(i)
			prev.Repeat = max(1, prev.Repeat) + 1
			continue
		}
		if n == limit {
			out.Truncated = true
			break
		}
		out.Lines = append(out.Lines, logLine{Offset: start + int64(i), Text: text})
		adjacent = true
	}
	out.Lines, out.Truncated = trimLogLines(out.Lines, budget, out.Truncated)
	slices.Reverse(out.Lines)
	// The first line of a suffix may be incomplete. Only trust early
	// termination if even the omitted group starts after a newline.
	return out, len(data) > 0
}

func cleanLogLine(text string) string {
	text = strings.TrimSuffix(text, "\r")
	if strings.ContainsRune(text, '\x1b') {
		return ansi.Strip(text)
	}
	return text
}

// Store only bounded excerpts. Byte offsets always address the original
// merged stream, including any removed ANSI sequences or CRLF delimiters.
func summarizeLog(ctx context.Context, data []byte, start int64, mode string, filter *regexp.Regexp, limit, around, budget int) logSummary {
	out := logSummary{Mode: mode, Lines: []logLine{}}
	var tail, details []logLine
	before := make([]logLine, 0, around)
	tailLimit := limit
	if mode == "summary" {
		tailLimit = min(5, limit)
	}
	tailCut := false
	after := 0
	appendLine := func(rows *[]logLine, line logLine, capacity int, keepLast bool) {
		list := *rows
		if n := len(list); n > 0 && list[n-1].Text == line.Text && list[n-1].last+1 == line.last {
			list[n-1].last = line.last
			list[n-1].Repeat = max(1, list[n-1].Repeat) + 1
			return
		}
		if len(list) >= capacity {
			if !keepLast {
				out.Truncated = true
				return
			}
			tailCut = true
			list = list[1:]
		}
		*rows = append(list, line)
	}
	// Lines are split lazily to avoid allocating one entry per byte on noisy logs.
	for raw := range strings.Lines(string(data)) {
		if ctx.Err() != nil {
			return out
		}
		offset := start
		start += int64(len(raw))
		out.Total++
		text := cleanLogLine(strings.TrimSuffix(raw, "\n"))
		if filter != nil && !filter.MatchString(text) {
			continue
		}
		out.Matched++
		bad := errorLine.MatchString(text) && (!zeroErrors.MatchString(text) || errorLine.MatchString(zeroErrors.ReplaceAllString(text, "")))
		if bad {
			out.Errors++
		} else if passedLine.MatchString(strings.TrimSpace(text)) {
			out.Passed++
		}
		line := logLine{Offset: offset, Text: text, last: out.Total}
		if mode == "tail" || (mode == "summary" && out.Errors == 0) {
			appendLine(&tail, line, tailLimit, true)
		}
		if mode == "tail" {
			continue
		}
		if bad {
			for _, prev := range before {
				appendLine(&details, prev, limit, false)
			}
			before = before[:0]
			after = around
			appendLine(&out.Lines, line, limit, false)
		} else if after > 0 {
			appendLine(&details, line, limit, false)
			after--
		} else if around > 0 {
			if len(before) == around {
				copy(before, before[1:])
				before = before[:around-1]
			}
			before = append(before, line)
		}
	}
	// Allocate the byte and line budgets to diagnostics before context.
	// The final sort restores chronological order for display.
	if mode == "tail" || (mode == "summary" && out.Errors == 0) {
		out.Truncated = tailCut
		slices.Reverse(tail)
		out.Lines = append(out.Lines, tail...)
	} else {
		out.Lines = append(out.Lines, details...)
		if len(out.Lines) > limit {
			out.Lines = out.Lines[:limit]
			out.Truncated = true
		}
	}
	out.Lines, out.Truncated = trimLogLines(out.Lines, budget, out.Truncated)
	slices.SortFunc(out.Lines, func(a, b logLine) int { return cmp.Compare(a.Offset, b.Offset) })
	return out
}

func trimLogLines(lines []logLine, budget int, truncated bool) ([]logLine, bool) {
	for i := range lines {
		if budget <= 0 {
			return lines[:i], true
		}
		line := &lines[i]
		text := strings.ToValidUTF8(line.Text, "�")
		n := min(len(text), budget, 1024)
		if n < len(text) {
			for n > 0 && !utf8.RuneStart(text[n]) {
				n--
			}
			truncated = true
		}
		line.Text = text[:n]
		budget -= n
	}
	return lines, truncated
}
