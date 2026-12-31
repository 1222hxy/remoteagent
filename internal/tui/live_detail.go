package tui

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"remoteagent/internal/host"
)

const (
	tabOverview = iota
	tabInput
	tabOutput
	tabLogs
	tabError
)

var tabNames = [...]string{"Overview", "Input", "Output", "Logs", "Error"}
var tabNamesZH = [...]string{"概览", "输入", "输出", "日志", "错误"}

func (m *livePanel) tabs(a host.Activity, w int, framed bool) string {
	var b strings.Builder
	gap := ""
	names := tabNames
	if m.Language != English {
		names = tabNamesZH
	}
	total := 2 * len(names)
	for _, name := range names {
		total += ansi.StringWidth(name)
	}
	if framed {
		gap = strings.Repeat(" ", min(5, max(0, (w-total)/8)))
	}
	for i, name := range names {
		if i > 0 {
			b.WriteString(shade(liveMuted, cardBG).Render(gap))
		}
		color := liveMuted
		if i == tabError && a.Failure != "" {
			color = liveRed
		}
		if w < total && i != m.tab {
			name = string([]rune(name)[0])
		}
		if i == m.tab {
			b.WriteString(shade(ink(liveBG).Bold(true), "#E78A65").Render(" " + name + " "))
		} else {
			b.WriteString(shade(color, cardBG).Render(" " + name + " "))
		}
	}
	result := ""
	if a.Seq != 0 && !framed {
		_, style := m.status(a)
		result = shade(style, cardBG).Render(" " + m.result(a) + " ")
		if ansi.StringWidth(result)+ansi.StringWidth(b.String()) > w {
			result = ""
		}
	}
	return joinLive(b.String(), result, w, cardBG)
}

func byteCount(n int64) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	if n >= 1024 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%d B", n)
}

func (m *livePanel) detailLines(a host.Activity, w, limit int) []string {
	t := m.Text
	width := max(1, w-4)
	wrap := func(s string) []string {
		if w == 0 {
			return strings.Split(plain(s), "\n")
		}
		return strings.Split(ansi.Hardwrap(plain(s), width, true), "\n")
	}
	if m.hide {
		return wrap(t("已隐藏详情，按 H 显示。", "Details hidden. Press H to show."))
	}
	if a.Seq == 0 {
		return wrap(t("收到请求后，在这里查看参数、结果和执行日志。", "Requests, results and logs appear here."))
	}
	stamp := a.Started.Format("15:04:05.000")
	took := elapsed(m.duration(a))
	name := oneLine(a.Tool)
	var lines []string
	add := func(s string) { lines = append(lines, wrap(s)...) }
	tail := strings.TrimRight(liveText(strings.ReplaceAll(a.Output, "\r\n", "\n")), "\n")
	switch m.tab {
	case tabInput:
		add(a.Input)
	case tabOutput:
		add(t("结果  ", "Result  ") + byteCount(int64(a.ResultBytes)))
		if a.Result != "" {
			add(a.Result)
		} else if a.Ended.IsZero() {
			add(t("等待响应…", "Waiting for response..."))
		} else {
			add(t("没有返回数据", "No result data"))
		}
	case tabLogs:
		add(stamp + "  " + name + "  " + t("开始", "started"))
		if a.TaskID != "" {
			add(t("任务  ", "Task  ") + a.TaskID)
		}
		if tail != "" {
			add(tail)
		}
		if !a.Ended.IsZero() {
			add(a.Ended.Format("15:04:05.000") + "  " + m.result(a) + "  " + took)
		}
	case tabError:
		if a.Failure == "" {
			add(t("暂无错误", "No errors"))
			break
		}
		add(oneLine(a.Failure) + "  " + m.result(a))
		if a.ErrorDetail != "" {
			add(liveText(a.ErrorDetail))
		}
		if tail != "" {
			add(tail)
		}
	default:
		if a.Tool == "request_admin_pwsh" && a.Failure == "" && !a.Ended.IsZero() {
			if _, handled := m.admin.notices[a.Seq]; !handled {
				add(t("管理员请求 · 尚未执行", "Admin request · Not executed"))
			} else {
				add(t("管理员请求 · 本机审核", "Admin request · Local review"))
			}
			add(m.adminHint(a))
			add(liveText(strings.ReplaceAll(a.Detail, "\r\n", "\n")))
			break
		}
		add(m.label(a) + "  /  " + name + "    " + stamp + "    " + took)
		if a.RequestID != "" {
			add(t("请求 ID  ", "Request ID  ") + a.RequestID)
		}
		if a.Progress != nil {
			info := t("已处理  ", "Processed  ") + byteCount(a.Progress.Completed)
			if a.Progress.Total > 0 {
				info += " / " + byteCount(a.Progress.Total)
			}
			add(info)
		}
		if s := m.detail(a); s != "" {
			add(t("❯ ", "> ") + s)
		}
		if a.Failure != "" && a.ErrorDetail != "" {
			add(oneLine(a.ErrorDetail))
		}
		if tail != "" {
			recent := wrap(tail)
			lines = append(lines, recent[max(0, len(recent)-max(1, limit-len(lines))):]...)
		} else if a.Ended.IsZero() {
			add(t("等待输出…", "Waiting for output..."))
		} else if a.ResultBytes > 0 {
			add(t("返回  ", "Result  ") + byteCount(int64(a.ResultBytes)))
		}
	}
	return lines
}

// Copy the same sanitized preview without terminal wrapping or styles.
func (m *livePanel) copyText(a host.Activity) string {
	if m.hide || a.Seq == 0 {
		return ""
	}
	if m.tab == tabOutput && a.Result != "" {
		return plain(a.Result)
	}
	return strings.Join(m.detailLines(a, 0, m.layout().limit), "\n")
}

type copyResult struct{ err error }

func copyPreview(s string) tea.Cmd {
	return func() tea.Msg { return copyResult{clipboard.WriteAll(s)} }
}

func (m *livePanel) detailPage() (host.Activity, []string, int) {
	l := m.layout()
	if len(l.items) == 0 {
		return host.Activity{}, nil, l.limit
	}
	a := l.items[l.index].Activity
	return a, m.detailLines(a, l.inner, l.limit), l.limit
}

// The host already indents and redacts JSON. Colour complete tokens on the
// visible lines only, so terminal escapes never cross a wrap or a page break.
var jsonToken = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|\b(?:true|false|null)\b|-?[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?`)

func highlightJSON(s string) string {
	var b strings.Builder
	last := 0
	for _, pos := range jsonToken.FindAllStringIndex(s, -1) {
		start, end := pos[0], pos[1]
		b.WriteString(shade(liveMuted, cardBG).Render(s[last:start]))
		style := liveGold
		if s[start] == '"' {
			style = liveGreen
			if strings.HasPrefix(strings.TrimLeft(s[end:], " "), ":") {
				style = liveInfo
			}
		}
		b.WriteString(shade(style, cardBG).Render(s[start:end]))
		last = end
	}
	b.WriteString(shade(liveMuted, cardBG).Render(s[last:]))
	return b.String()
}

func (m *livePanel) renderDetail(a host.Activity, w, limit int) []string {
	lines := m.detailLines(a, w, limit)
	maxScroll := max(0, len(lines)-limit)
	offset := min(maxScroll, m.scroll)
	if m.tab == tabLogs {
		offset = maxScroll - offset
	}
	result := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		s := ""
		if i+offset < len(lines) {
			s = lines[i+offset]
		}
		color := liveTextStyle
		switch {
		case m.hide || a.Seq == 0:
			color = liveMuted
		case m.tab == tabError && a.Failure != "":
			color = liveRed
		case m.tab == tabOverview && a.Tool == "request_admin_pwsh" && i+offset < 2:
			color = liveGold
		case m.tab == tabInput || m.tab == tabOutput:
			color = liveInfo
		case m.tab == tabOverview && i+offset == 0:
			color = liveInfo
		case strings.HasPrefix(s, m.Text("❯ ", "> ")):
			color = liveAccent
		}
		mark := "  "
		if maxScroll > 0 {
			if i == 0 && offset > 0 {
				mark = m.Text("↑ ", "^ ")
			}
			if i == limit-1 && offset < maxScroll {
				mark = m.Text("↓ ", "v ")
			}
		}
		line := m.pad(mark+s, w)
		if !m.hide && a.Seq != 0 && (m.tab == tabInput || (m.tab == tabOutput && i+offset > 0 && a.Result != "")) {
			result = append(result, highlightJSON(line))
		} else {
			result = append(result, shade(color, cardBG).Render(line))
		}
	}
	return result
}
