package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"remoteagent/internal/host"
)

type livePanel struct {
	Language
	name, url     string
	latency       func() time.Duration
	usage         usageSample
	expanded      map[uint64]bool
	tab, scroll   int
	read          host.ActivitySource
	connection    func() (string, bool)
	state         string
	online        bool
	width, height int
	start, now    time.Time
	rows          []host.Activity
	focus         uint64
	hide, confirm bool
	urlHidden     bool
	copyUntil     time.Time
	copyFailed    bool
	admin         adminConsole
	updates       *updateCenter
}

func newLivePanel(lang Language, name, base string, read host.ActivitySource, conn func() (string, bool)) *livePanel {
	now := time.Now()
	state, online := conn()
	return &livePanel{Language: lang, name: name, url: strings.TrimRight(base, "/") + "/mcp", read: read, connection: conn,
		state: state, online: online, expanded: make(map[uint64]bool), usage: usageSample{-1, -1}, width: 80, height: 24, start: now, now: now, rows: read()}
}
func (m *livePanel) run(ctx context.Context) error {
	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithAltScreen()).Run()
	return err
}

type liveTick time.Time

// A legacy console cannot redraw the screen. Print changes once and keep
// the normal line-mode menu available while a task runs.
func (m *livePanel) printChanges(parent context.Context) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		previous := map[uint64]host.Activity{}
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				rows := m.read()
				next := make(map[uint64]host.Activity, len(rows))
				for i := len(rows) - 1; i >= 0; i-- {
					a := rows[i]
					next[a.Seq] = a
					old, seen := previous[a.Seq]
					if !seen || old.Ended != a.Ended {
						fmt.Printf("\n%s  %s  %s  %s\n", a.Started.Format("15:04:05"), m.result(a), m.label(a), m.detail(a))
						if a.Tool == "request_admin_pwsh" && a.Failure == "" && !a.Ended.IsZero() {
							fmt.Println(m.Text("未执行。请核对预览，在本机以管理员身份打开 pwsh 并手动确认 UAC。", "Not executed. Review the preview, open pwsh as administrator locally and confirm UAC."))
						}
					}
					if a.Offset > old.Offset {
						// Sanitize the full preview before displaying its last line.
						lines := strings.Split(strings.TrimSpace(liveText(a.Output)), "\n")
						fmt.Println("  > " + ansi.Truncate(lines[len(lines)-1], 160, "..."))
					}
				}
				previous = next
			}
		}
	}()
	return func() { cancel(); <-done }
}
func (m *livePanel) Init() tea.Cmd {
	return tea.Batch(m.nextTick(), readUsage)
}
func (m *livePanel) nextTick() tea.Cmd {
	interval := 250 * time.Millisecond
	for _, a := range m.rows {
		if a.Ended.IsZero() {
			interval = 120 * time.Millisecond
			break
		}
	}
	return tea.Tick(interval, func(t time.Time) tea.Msg { return liveTick(t) })
}

type activityRow struct {
	host.Activity
	count    int
	group    uint64
	expanded bool
}

func sameGroup(a, b host.Activity) bool {
	if a.Ended.IsZero() || b.Ended.IsZero() || a.Failure != b.Failure || a.Tool != b.Tool || a.Detail != b.Detail {
		return false
	}
	switch a.Tool {
	case "get_system", "get_disk", "get_hardware", "list_disks", "list_processes", "list_software", "get_task_status", "read_task_output", "take_screenshot", "list_files", "get_file_info", "read_file", "read_lines", "get_task_history", "wait_tasks", "directory_tree", "read_multiple_files":
		return true
	}
	return false
}
func (m *livePanel) grouped() ([]activityRow, int) {
	items := make([]activityRow, 0, len(m.rows))
	selectedIndex := 0
	for i := 0; i < len(m.rows); {
		end := i + 1
		for end < len(m.rows) && sameGroup(m.rows[i], m.rows[end]) {
			end++
		}
		id := m.rows[end-1].Seq
		open := end-i > 1 && m.expanded[id]
		for k := i; k < end; k++ {
			if m.rows[k].Seq == m.focus {
				selectedIndex = len(items)
				if k != i && !open {
					selectedIndex--
				}
			}
			if k == i || open {
				items = append(items, activityRow{m.rows[k], end - i, id, open})
			}
		}
		i = end
	}
	if m.focus == 0 {
		// Stay with ongoing work while frequent status polls come in.
		for i, a := range items {
			if a.Ended.IsZero() {
				return items, i
			}
		}
		for i, a := range items {
			if a.Tool != "read_task_output" && a.Tool != "get_task_status" {
				return items, i
			}
		}
	}
	return items, max(0, selectedIndex)
}

func (m *livePanel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case adminDecision:
		return m, m.afterReview(v)
	case adminOpened:
		m.finishAdmin(v.message)
	case copyResult:
		m.copyUntil = m.now.Add(2 * time.Second)
		m.copyFailed = v.err != nil
	case usageSample:
		m.usage = v
		return m, tea.Tick(time.Second, func(time.Time) tea.Msg { return readUsage() })
	case liveTick:
		m.now = time.Time(v)
		state, online := m.connection()
		if online != m.online || state != m.state {
			m.state, m.online, m.start = state, online, m.now
		}
		m.rows = m.read()
		if m.focus != 0 || len(m.expanded) > 0 || len(m.admin.notices) > 0 {
			ids := make(map[uint64]bool, len(m.rows))
			for _, a := range m.rows {
				ids[a.Seq] = true
			}
			if !ids[m.focus] {
				m.focus = 0
			}
			for id := range m.admin.notices {
				if !ids[id] {
					delete(m.admin.notices, id)
				}
			}
			for id := range m.expanded {
				if !ids[id] {
					delete(m.expanded, id)
				}
			}
		}
		return m, m.nextTick()
	case tea.WindowSizeMsg:
		m.width, m.height = max(2, v.Width), max(1, v.Height)
	case tea.KeyMsg:
		if v.Paste {
			return m, nil
		}
		key := strings.ToLower(v.String())
		if m.confirm {
			m.confirm = false
			if key == "2" || key == "y" {
				return m, tea.Quit
			}
			return m, nil
		}
		items, i := m.grouped()
		switch key {
		case "a":
			if len(items) > 0 && m.canOpenAdmin(items[i].Activity) {
				return m, m.reviewAdmin(items[i].Activity)
			}
		case "esc", "q", "2", "ctrl+c":
			m.confirm = true
		case "h":
			m.hide = !m.hide
			m.copyUntil = time.Time{}
		case "c":
			if len(items) > 0 {
				if s := m.copyText(items[i].Activity); s != "" {
					return m, copyPreview(s)
				}
			}
		case "u":
			if !m.hide {
				m.urlHidden = !m.urlHidden
			}
		case "end", "home", " ":
			m.focus = 0
			m.scroll = 0
		case "tab", "right", "shift+tab", "left":
			d := 1
			if key == "left" || key == "shift+tab" {
				d = -1
			}
			m.tab = (m.tab + d + len(tabNames)) % len(tabNames)
			m.scroll = 0
			if len(items) > 0 {
				m.focus = items[i].Seq
			}
		case "pgup", "pgdown":
			if len(items) > 0 {
				m.focus = items[i].Seq
			}
			_, lines, limit := m.detailPage()
			step := min(limit, max(1, m.height/4))
			if key == "pgup" {
				step = -step
			}
			if m.tab == tabLogs {
				step = -step
			}
			m.scroll = min(max(0, len(lines)-limit), max(0, m.scroll+step))
		case "enter":
			if len(items) > 0 && items[i].count > 1 {
				r := items[i]
				if r.expanded {
					delete(m.expanded, r.group)
				} else {
					m.expanded[r.group] = true
				}
				m.focus = r.Seq
				if r.expanded {
					for _, item := range items {
						if item.group == r.group {
							m.focus = item.Seq
							break
						}
					}
				}
				m.scroll = 0
			}
		case "up", "down":
			if len(items) > 0 {
				if key == "up" {
					i--
				} else {
					i++
				}
				m.focus = items[min(len(items)-1, max(0, i))].Seq
				m.scroll = 0
			}
		}
	}
	return m, nil
}

var liveNames = map[string][2]string{
	"request_admin_pwsh": {"管理员请求", "Admin request"},
	"write_stdin":        {"终端输入", "Send input"}, "get_task_history": {"任务历史", "History"}, "list_disks": {"磁盘列表", "Disks"},
	"search_files": {"查找文件", "Find files"}, "grep_files": {"搜索内容", "Search"}, "read_lines": {"按行读取", "Read lines"}, "get_file_info": {"文件信息", "File info"}, "download_file": {"下载文件", "Download"},
	"run_command": {"执行命令", "Command"}, "take_screenshot": {"截取屏幕", "Screenshot"},
	"get_system": {"系统概览", "System"}, "get_hardware": {"硬件信息", "Hardware"}, "get_disk": {"磁盘用量", "Disk usage"},
	"list_processes": {"进程列表", "Processes"}, "list_software": {"软件列表", "Software"},
	"list_files": {"浏览目录", "Directory"}, "read_file": {"读取文件", "Read file"}, "write_file": {"写入文件", "Write file"},
	"manage_file": {"管理文件", "Manage file"}, "stop_task": {"终止任务", "Stop task"},
	"get_task_status": {"任务状态", "Task status"}, "read_task_output": {"读取输出", "Read output"},
	"directory_tree": {"目录树", "Directory tree"}, "read_multiple_files": {"批量读取", "Read files"}, "edit_file": {"编辑文件", "Edit file"}, "wait_tasks": {"等待任务", "Wait for tasks"},
}

func (m *livePanel) label(a host.Activity) string {
	if s, ok := liveNames[a.Tool]; ok {
		return m.Text(s[0], s[1])
	}
	return m.Text("未知请求", "Unknown")
}

// Always strip terminal escapes before styling. Mask common credential
// assignments in both shell input and output; H hides the entire preview.

func liveText(s string) string {
	s = strings.ToValidUTF8(plain(strings.ReplaceAll(s, "\r", "\n")), "")
	return host.RedactActivity(s)
}
func oneLine(s string) string { return strings.Join(strings.Fields(liveText(s)), " ") }
func (m *livePanel) detail(a host.Activity) string {
	if m.hide {
		return ""
	}
	return oneLine(a.Detail)
}

func (m *livePanel) status(a host.Activity) (string, lipgloss.Style) {
	if a.Ended.IsZero() {
		return m.spinner() + m.Text(" 运行中", " RUN"), liveInfo
	}
	if a.Failure != "" {
		return m.Text("× 失败", "! FAIL"), liveRed
	}
	if a.Tool == "request_admin_pwsh" {
		return m.Text("◇ 提示", "* NOTICE"), liveGold
	}
	return m.Text("✓ 完成", "+ OK"), liveGreen
}
func (m *livePanel) result(a host.Activity) string {
	if a.ExitCode != nil {
		return fmt.Sprintf(m.Text("退出码 %d", "exit %d"), *a.ExitCode)
	}
	if a.Failure != "" {
		return oneLine(a.Failure)
	}
	s, _ := m.status(a)
	return s
}

func elapsed(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", max(0, d.Milliseconds()))
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	default:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
}
