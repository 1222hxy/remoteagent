package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"remoteagent/internal/host"
)

const slowRequest = 2 * time.Second

func (m *livePanel) duration(a host.Activity) time.Duration {
	end := a.Ended
	if end.IsZero() {
		end = m.now
	}
	return max(0, end.Sub(a.Started))
}

func (m *livePanel) banner(w int) string {
	var start time.Time
	running, failed, notices := 0, 0, 0
	for _, a := range m.rows {
		if a.Ended.IsZero() {
			running++
			if start.IsZero() || a.Started.Before(start) {
				start = a.Started
			}
		} else if a.Failure != "" {
			failed++
		} else if a.Tool == "request_admin_pwsh" {
			notices++
		}
	}
	label := m.Text(" 实时活动", " Activity")
	if running != 0 {
		label += "   " + m.busy(start)
	}
	counts := fmt.Sprintf(m.Text("%d 运行中   %d 完成   %d 失败 ", "%d running   %d done   %d failed "), running, len(m.rows)-running-failed-notices, failed)
	if notices != 0 && w >= 72 {
		counts = fmt.Sprintf(m.Text("%d 提示   ", "%d notices   "), notices) + counts
	}
	if w < 56 {
		counts = fmt.Sprintf("%d / %d ", running, len(m.rows))
	}
	return joinLive(shade(liveAccent, liveBG).Render(label), shade(liveMuted, liveBG).Render(counts), w, liveBG)
}

func (m *livePanel) tableRow(row activityRow, w int, selected, heading bool) string {
	a := row.Activity
	bg := liveBG
	if selected {
		bg = focusBG
	}
	cell := func(s string, n int, style lipgloss.Style) string {
		if heading {
			style = liveMuted
		}
		return shade(style, bg).Render(m.pad(s, n))
	}
	mark, stamp, status, label, detail, duration := "  ", a.Started.Format("15:04:05"), "", m.label(a), m.detail(a), elapsed(m.duration(a))
	status, sc := m.status(a)
	dc := liveMuted
	if m.duration(a) >= slowRequest {
		dc = liveGold
	}
	if selected {
		mark = m.Text("❯ ", "> ")
	}
	if row.count > 1 {
		if row.expanded {
			label = m.Text("▾ ", "- ") + label
		} else {
			label = m.Text("▸ ", "+ ") + label + m.Text(" ×", " x") + fmt.Sprint(row.count)
		}
	}
	if detail == "" && !m.hide {
		detail = m.Text("—", "-")
	}
	if heading {
		stamp, status, label, detail, duration = m.Text("时间", "Time"), m.Text("状态", "Status"), m.Text("操作", "Operation"), m.Text("参数", "Arguments"), m.Text("耗时", "Time")
	}
	if w < 51 {
		return joinLive(cell(mark, 2, liveAccent)+cell(status, 9, sc)+cell(label, 16, liveTextStyle), cell(duration+" ", ansi.StringWidth(duration)+1, dc), w, bg)
	}
	labelWidth := min(26, max(16, w/5))
	pad := min(6, max(0, (w-80)/12))
	detailWidth := w - 2 - 2*(10+pad) - labelWidth - 10
	return cell(mark, 2, liveAccent) + cell(stamp, 10+pad, liveMuted) + cell(status, 10+pad, sc) + cell(label, labelWidth, liveTextStyle) + cell(detail, detailWidth, liveMuted) +
		cell(strings.Repeat(" ", max(0, 9-ansi.StringWidth(duration)))+duration+" ", 10, dc)
}

func (m *livePanel) footer(w int) string {
	t := m.Text
	if m.confirm {
		return shade(liveRed.Bold(true), liveBG).Render(m.pad(t(" 2 停止 MCP 并结束受管任务  /  Esc 取消", " 2 Stop MCP  /  Esc cancel   Stopping ends managed tasks"), w))
	}
	hide := t("H 隐藏", "H hide")
	if m.hide {
		hide = t("H 显示", "H show")
	}
	stop := t("  2 停止", "  2 stop")
	if !m.hide && m.now.Before(m.copyUntil) {
		msg, style := t(" 已复制", " Copied"), liveGreen
		if m.copyFailed {
			msg, style = t(" 剪贴板不可用", " Clipboard unavailable"), liveRed
		}
		return joinLive(shade(style, liveBG).Render(msg), shade(liveMuted, liveBG).Render(stop), w, liveBG)
	}
	if !m.hide {
		if len(m.rows) != 0 {
			hide = t("C 复制  ", "C copy  ") + hide
		}
		hide += t("  U 地址", "  U URL")
	}
	for _, keys := range []string{
		t(" ↑↓ 选择  Enter 折叠  Tab 详情  PgUp/Dn 翻页  End 跟随  ", " Up/Down  Enter fold  Tab details  PgUp/Dn  End follow  "),
		t(" ↑↓  Enter 折叠  Tab 详情  PgUp/Dn  End  ", " Up/Down  Enter fold  Tab  PgUp/Dn  End  "),
		t(" ↑↓  Enter  Tab  ", " Up/Down  Enter  Tab  "),
		" Tab  ", "",
	} {
		if s := keys + hide + stop; ansi.StringWidth(s) <= w {
			return shade(liveMuted, liveBG).Render(m.pad(s, w))
		}
	}
	if !m.hide && w >= 20 {
		return shade(liveMuted, liveBG).Render(m.pad("C  H  U URL"+stop, w))
	}
	return shade(liveMuted, liveBG).Render(m.pad(strings.TrimSpace(stop), w))
}

// The border and its padding consume two cells per side. Compute all widths
// in terminal cells so Chinese text and ASCII terminals stay aligned.
func (m *livePanel) frameTop(w int, left, right string) string {
	line := m.Text("─", "-")
	right = ansi.Truncate(right, w-15, "...")
	left = ansi.Truncate(left, w-6-ansi.StringWidth(right), "...")
	n := max(0, w-4-ansi.StringWidth(left)-ansi.StringWidth(right))
	return liveAccent.Render(m.Text("╭─", "+-")) + left + liveAccent.Render(strings.Repeat(line, n)) + right + liveAccent.Render(m.Text("─╮", "-+"))
}

func (m *livePanel) frameRow(w int, line string) string {
	bar := liveAccent.Render(m.Text("│", "|"))
	blank := shade(liveTextStyle, cardBG)
	return bar + blank.Render(" ") + line + blank.Render(strings.Repeat(" ", max(1, w-3-ansi.StringWidth(line)))) + bar
}

func (m *livePanel) frameBottom(w int) string {
	return liveAccent.Render(m.Text("╰", "+") + strings.Repeat(m.Text("─", "-"), w-2) + m.Text("╯", "+"))
}

type liveLayout struct {
	width, margin, inner, visible, limit int
	top                                  []string
	items                                []activityRow
	index                                int
	framed, spaced, roomy                bool
}

func (m *livePanel) layout() liveLayout {
	h := max(1, m.height-1)
	l := liveLayout{width: max(1, m.width-1)}
	l.framed = h >= 18 && l.width >= 52
	l.spaced = l.framed && h >= 21
	l.roomy = l.framed && h >= 30
	if l.width >= 104 {
		l.margin = 2
	} else if l.width >= 74 {
		l.margin = 1
	}
	l.width -= l.margin * 2
	l.inner = l.width
	if l.framed {
		l.inner -= 4
	}
	l.items, l.index = m.grouped()
	space := h - 5 // banner, column headings, tabs, bottom rule, footer
	if l.framed {
		space--
	}
	if l.spaced {
		space -= 2
	}
	if l.roomy {
		space -= 2
	}
	// Even a wrapped URL must leave room for an activity and its details.
	l.top = m.header(l.width, l.framed, l.roomy, max(4, space-2))
	space -= len(l.top)
	minimum := 1
	if l.spaced {
		minimum = 3
	}
	l.visible = min(max(minimum, len(l.items)), max(1, (space-1)/2), 16)
	l.limit = max(1, space-l.visible)
	return l
}

func (m *livePanel) View() string {
	l := m.layout()
	w, rows, items, index, n := l.width, l.top, l.items, l.index, l.visible
	h := max(1, m.height-1)
	if h < 11 || w < 23 {
		if len(items) > 0 {
			a := items[index].Activity
			rows = append(rows, m.label(a)+" "+m.result(a), m.detail(a))
		}
		rows = rows[:min(len(rows), h-1)]
		for len(rows) < h-1 {
			rows = append(rows, "")
		}
	} else {
		if l.spaced {
			rows = append(rows, "")
		}
		rows = append(rows, m.banner(w), m.tableRow(activityRow{}, w, false, true))
		first := max(0, index-n+1)
		var a host.Activity
		if len(items) > 0 {
			a = items[index].Activity
		}
		for i := first; i < first+n; i++ {
			if i < len(items) {
				rows = append(rows, m.tableRow(items[i], w, i == index, false))
				continue
			}
			text := ""
			if i == 0 {
				text = m.Text("  等待 ChatGPT 调用工具…", "  Waiting for a tool call from ChatGPT...")
			}
			rows = append(rows, shade(liveMuted, liveBG).Render(m.pad(text, w)))
		}
		if l.spaced {
			rows = append(rows, "")
		}
		tabs := m.tabs(a, l.inner, l.framed)
		details := m.renderDetail(a, l.inner, l.limit)
		if l.framed {
			title := m.Text(" 操作详情 ", " Details ")
			if a.Tool == "run_command" || a.Seq == 0 {
				title = m.Text(" 命令输出 ", " Command output ")
			}
			if a.TaskID != "" && !m.hide && w >= 68 {
				title += "#" + a.TaskID[:min(8, len(a.TaskID))] + " "
			}
			right := ""
			if a.Seq != 0 {
				_, style := m.status(a)
				right = style.Render(" " + m.result(a) + " ")
			}
			rows = append(rows, m.frameTop(w, liveAccent.Render(title), right), m.frameRow(w, tabs))
			if l.roomy {
				rows = append(rows, m.frameRow(w, ""))
			}
			for _, s := range details {
				rows = append(rows, m.frameRow(w, s))
			}
			if l.roomy {
				rows = append(rows, m.frameRow(w, ""))
			}
			rows = append(rows, m.frameBottom(w))
		} else {
			rows = append(rows, tabs)
			rows = append(rows, details...)
			rows = append(rows, shade(liveDim, liveBG).Render(strings.Repeat(m.Text("─", "-"), w)))
		}
	}
	rows = append(rows, m.footer(w))
	indent := strings.Repeat(" ", l.margin)
	for i := range rows {
		rows[i] = indent + ansi.Truncate(rows[i], w, "")
	}
	return strings.Join(rows, "\n")
}
