package tui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"remoteagent/internal/version"
)

var (
	accent   = lipgloss.NewStyle().Foreground(lipgloss.Color("#D97757")).Bold(true)
	muted    = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	green    = lipgloss.NewStyle().Foreground(lipgloss.Color("107"))
	selected = lipgloss.NewStyle().Foreground(lipgloss.Color("111")).Bold(true)
)

// Commands can print arbitrary bytes. Never pass terminal control sequences
// through to the renderer. Keep split UTF-8 bytes together between reads.
func plain(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\t", "    ")
	return strings.Map(func(r rune) rune {
		if r == '\n' || unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
}

func (m *model) appendText(s string) {
	if s == "" {
		return
	}
	const limit = 64 << 10
	m.transcript += s
	if !m.lineMode && len(m.transcript) > limit {
		m.transcript = m.Text("… 仅保留最近输出\n", "... Showing recent output only\n") + m.transcript[len(m.transcript)-limit:]
	}
}

func (m *model) print(format string, a ...any) {
	if m.transcript != "" && !strings.HasSuffix(m.transcript, "\n") {
		m.appendText("\n")
	}
	m.appendText(fmt.Sprintf(format, a...) + "\n")
}

func (m *model) lines() []string {
	if m.transcript == "" {
		return nil
	}
	s := strings.TrimSuffix(plain(m.transcript), "\n")
	return strings.Split(ansi.Hardwrap(s, max(1, m.width-2), true), "\n")
}

func (m *model) shell() string {
	if m.platform == "windows" {
		return "PowerShell"
	}
	return "/bin/sh"
}

func (m *model) prompt() []string {
	rule := muted.Render(strings.Repeat(m.Text("─", "-"), m.width-1))
	if m.busy != "" {
		return []string{rule, " " + accent.Render(m.Text("✻ ", "* ")) + m.busy, rule, muted.Render(m.Text(" Ctrl+C / Esc 停止等待，远端任务继续运行", " Ctrl+C / Esc stop waiting. Remote tasks may keep running."))}
	}
	rows := []string{rule, " " + m.input.View(), rule}
	options := m.options()
	if n := len(options); n > 0 {
		count := min(n, max(1, min(6, m.height-8)))
		first := min(n-count, max(0, m.selected-count+1))
		for i := first; i < first+count; i++ {
			o := options[i]
			label := strings.TrimPrefix(strings.TrimPrefix(o.name, "/devices "), "/logs ")
			text := fmt.Sprintf("%-12s %s", label, o.hint)
			if i == m.selected {
				rows = append(rows, selected.Render(m.Text(" ❯ ", " > ")+text))
			} else {
				rows = append(rows, "   "+text)
			}
		}
		return append(rows, muted.Render(fmt.Sprintf(m.Text(" %d/%d  ↑↓ 选择  Enter 确定  Tab 补全  Esc 取消", " %d/%d  Up/Down select  Enter accept  Tab complete  Esc cancel"), m.selected+1, n)))
	}
	hint := m.Text("/ 命令   ↑↓ 历史   PgUp/PgDn 翻页   /exit 退出", "/ commands   Up/Down history   PgUp/PgDn scroll   /exit quit")
	if m.unified {
		hint = m.Text("/ 操作   ↑↓ 历史   /route 线路   Ctrl+C 取消   Esc 设备列表", "/ commands   Up/Down history   /route paths   Ctrl+C cancel   Esc devices")
	}
	if m.feedback != "" {
		hint = m.feedback
	}
	if m.scroll > 0 {
		hint = m.Text("PgDn 返回最新输出", "PgDn for newer output")
	}
	return append(rows, muted.Render(" "+hint))
}

func (m Language) pad(s string, w int) string {
	s = ansi.Truncate(s, w, m.Text("…", "..."))
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

func (m *model) welcome() []string {
	w := min(m.width-1, 92)
	label := " RemoteAgent v" + version.Current + " "
	top := accent.Render(m.Text("╭──", "+--") + label + strings.Repeat(m.Text("─", "-"), w-4-len(label)) + m.Text("╮", "+"))
	bar := accent.Render(m.Text("│", "|"))
	row := func(left, right string) string {
		return bar + m.pad(left, 26) + muted.Render(m.Text("│", "|")) + m.pad("  "+right, w-29) + bar
	}
	return []string{
		top,
		row("", ""),
		row(m.Text("   欢迎使用 RemoteAgent", "  Welcome to RemoteAgent"), accent.Render(m.Text("快速开始", "Quick start"))),
		row(accent.Render(m.Text("        ▄████████▄", "        +--------+")), m.Text("/devices   选择已配对的设备", "/devices   Select a device")),
		row(accent.Render(m.Text("        █  ❯_    █", "        |  >_    |")), m.Text("/system    查看资源用量", "/system    Check resources")),
		row(accent.Render(m.Text("        ▀▀▀▀██▀▀▀▀", "        +--------+")), m.Text("/tasks     查看任务与会话", "/tasks     Tasks and sessions")),
		row(accent.Render(m.Text("          ▀▀▀▀▀▀", "           _||_")), m.Text("/pair      我的设备或局域网配对", "/pair      Connect a device")),
		row(muted.Render(fmt.Sprintf(m.Text("       已登记 %d 台设备", "    Paired devices: %d"), len(m.devices))), muted.Render(m.Text("输入 Shell 命令，回车执行", "Enter runs commands directly."))),
		row("", ""),
		accent.Render(m.Text("╰", "+") + strings.Repeat(m.Text("─", "-"), w-2) + m.Text("╯", "+")),
	}
}

func (m *model) View() string {
	bottom := m.prompt()
	room := m.height - len(bottom)
	title := accent.Render(m.Text(" ✻ RemoteAgent", " * RemoteAgent"))
	if m.platform != "" {
		sep := m.Text("  ·  ", "  |  ")
		title += green.Render(m.Text("  ● ", "  * ")+m.health.latency) + "  " + m.target.Name + muted.Render(sep+plain(m.route)+sep+m.shell())
	} else if m.target.Name != "" && m.health.offline {
		title += accent.Render(m.Text("  ○ 已断开  ", "  ! Disconnected  ")+m.target.Name) + muted.Render(m.Text("  /info 重试", "  /info retry"))
	} else if m.target.Name != "" {
		title += accent.Render(m.Text("  ○ ", "  ? ")+m.target.Name) + muted.Render(m.Text("  /info 重新核验", "  /info to verify again"))
	} else {
		title += muted.Render(m.Text("  /devices 选择设备", "  /devices to select a device"))
	}
	head := []string{title, ""}
	lines := m.lines()
	// Reserve the menu's height so typing doesn't toggle the banner.
	if m.target.Name == "" && m.width >= 66 && m.height >= 22+len(lines) && room >= 12+len(lines) && m.scroll == 0 {
		head = append(m.welcome(), "")
	}
	if room < 3 {
		head = nil
	}
	rows := head
	if space := room - len(head); space > 0 {
		end := len(lines) - min(m.scroll, max(0, len(lines)-space))
		for _, s := range lines[max(0, end-space):end] {
			if strings.HasPrefix(s, m.Text("❯ ", "> ")) {
				s = accent.Render(s)
			}
			rows = append(rows, " "+s)
		}
	}
	rows = append(rows, bottom...)
	rows = rows[max(0, len(rows)-m.height):]
	for i, s := range rows {
		rows[i] = ansi.Truncate(s, m.width-1, "")
	}
	return strings.Join(rows, "\n")
}
