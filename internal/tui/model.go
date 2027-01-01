// Package tui provides the interactive ractl console.
package tui

import (
	"context"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	p "remoteagent/internal/protocol"
)

type sender func(context.Context, control.Command) p.Response

type model struct {
	Language
	health                      healthState
	unknownCommand              bool
	outputTail                  string
	ctx                         context.Context
	send                        sender
	input                       textinput.Model
	width, height               int
	devices                     []config.Device
	jobs                        []p.Status
	target                      config.Device
	platform, route             string
	selected, scroll            int
	history                     []string
	pos                         int
	draft                       string
	transcript                  string
	busy                        string
	cancel                      context.CancelFunc
	stopping                    bool
	lineMode                    bool
	changeLanguage              bool
	unified, back, pair         bool
	routes, devicesBack, detail bool
	feedback                    string
	initial                     string
}

func newModel(ctx context.Context, name string, lang Language, send sender) *model {
	input := textinput.New()
	input.Prompt = lang.Text("❯ ", "> ")
	input.PromptStyle = accent
	input.Placeholder = lang.Text("输入 / 查看命令", "Type / for commands")
	input.PlaceholderStyle = muted
	input.Cursor.SetMode(cursor.CursorStatic)
	input.Focus()
	input.Width = 74
	return &model{Language: lang, ctx: ctx, send: send, input: input, width: 80, height: 24, initial: name}
}

type result struct {
	q control.Command
	r p.Response
}

func (m *model) Init() tea.Cmd {
	return m.request(m.Text("读取设备", "Loading devices"), control.Command{Action: "devices", Value: m.initial})
}

// Only one foreground request is outstanding. Cancellation waits for its receipt before
// accepting new input, especially when the command might have been submitted.
func (m *model) request(label string, q control.Command) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel, m.busy = cancel, label
	return func() tea.Msg {
		defer cancel()
		return perform(ctx, m.send, q)
	}
}

func (m *model) remote(label string, call p.Request) tea.Cmd {
	return m.request(label, control.Command{Action: "remote", Device: m.target.Name, Pin: m.target.Pin, Call: call})
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = max(1, v.Width), max(1, v.Height)
		m.input.Width = max(1, m.width-6)
		return m, nil
	case healthTick:
		return m, m.ping()
	case healthReply:
		if m.health.epoch == v.epoch && v.q.Pin == m.target.Pin && v.q.Device == m.target.Name {
			m.verified(v.q, v.r)
		}
		return m, pingLater()
	case result:
		m.cancel()
		m.busy, m.cancel = "", nil
		if m.stopping {
			m.stopping = false
			if v.q.Call.Op == "probe" || v.q.Action == "devices" {
				m.print("%s", m.Text("已取消核验。输入 /info 重试或 /pair 选择设备。", "Verification cancelled. Use /info or /pair."))
			} else {
				m.print("%s", m.Text("○ 已停止本地等待，未发送远端终止请求。", "* Stopped waiting. No remote stop request was sent."))
			}
			switch v.q.Call.Op {
			case "read":
				m.print(m.Text("  继续查看  /logs %s", "  Follow with /logs %s"), v.q.Call.ID)
			case "start":
				if v.r.Status != nil && p.ValidID(v.r.TaskID) {
					m.print(m.Text("  继续查看  /logs %s", "  Follow with /logs %s"), v.r.TaskID)
				} else {
					m.receiptHint(v.q)
				}
			}
			return m, nil
		}
		next := m.receive(v.q, v.r)
		if v.q.Call.Op == "probe" && !m.lineMode && !m.health.started && next == nil {
			m.health.started = true
			return m, pingLater()
		}
		return m, next
	case tea.KeyMsg:
		m.feedback = ""
		switch v.Type {
		case tea.KeyPgUp, tea.KeyPgDown:
			page := max(1, m.height-10)
			if v.Type == tea.KeyPgUp {
				m.scroll = min(m.scroll+page, max(0, len(m.lines())-1))
			} else {
				m.scroll = max(0, m.scroll-page)
			}
			return m, nil
		case tea.KeyCtrlC, tea.KeyEsc:
			switch {
			case m.cancel != nil:
				m.cancel()
				m.stopping = true
				m.busy = m.Text("停止等待", "Stopping")
			case m.input.Value() != "":
				m.reset()
			case v.Type == tea.KeyEsc && m.unified:
				m.devicesBack = true
				return m, tea.Quit
			case v.Type == tea.KeyCtrlC:
				m.scroll = 0
				m.feedback = m.Text("没有正在等待的命令。按 / 查看操作，输入 /exit 退出。", "Nothing to cancel. Press / for commands or /exit to quit.")
			}
			return m, nil
		}
		if m.busy != "" {
			return m, nil
		}
		m.scroll = 0
		if v.Type == tea.KeyRunes && strings.HasPrefix(string(v.Runes), "/") && m.input.Value() == "/devices " {
			m.reset()
		}
		options := m.options()
		switch v.Type {
		case tea.KeyUp, tea.KeyDown:
			delta := 1
			if v.Type == tea.KeyUp {
				delta = -1
			}
			if n := len(options); n > 0 {
				m.selected = (m.selected + delta + n) % n
			} else {
				if m.pos == len(m.history) {
					m.draft = m.input.Value()
				}
				m.pos = min(len(m.history), max(0, m.pos+delta))
				value := m.draft
				if m.pos < len(m.history) {
					value = m.history[m.pos]
				}
				m.set(value)
			}
			return m, nil
		case tea.KeyTab, tea.KeyEnter:
			line := strings.TrimSpace(m.input.Value())
			if len(options) > 0 {
				line = options[m.selected].name
				if v.Type == tea.KeyTab || line == "/run" || line == "/logs" {
					if line == "/run" || line == "/logs" || line == "/devices" {
						line += " "
					}
					m.set(line)
					return m, nil
				}
			}
			if v.Type == tea.KeyEnter {
				if line != "" {
					return m, m.submit(line)
				}
				m.set("/")
			}
			return m, nil
		}
	}
	if m.busy != "" {
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.selected = 0
	return m, cmd
}

type option struct{ name, hint string }

func (m *model) commands() []option {
	options := []option{
		{"/devices", m.Text("选择或切换设备", "Select a paired device")},
		{"/pair", m.Text("选择或添加设备", "Choose or add a device")},
		{"/id", m.Text("查看主控指纹（中转配对）", "Show controller fingerprint")},
		{"/routes", m.Text("配置通道和自动选路", "Configure routes and failover")},
		{"/lang", m.Text("语言和兼容模式", "Language and console mode")},
		{"/info", m.Text("核验身份与系统版本", "Verify device identity and OS")},
		{"/system", m.Text("查看 CPU、内存和磁盘", "Show CPU, memory and disk usage")},
		{"/route", m.Text("测试通道与延迟", "Check routes and latency")},
		{"/tasks", m.Text("列出任务和持久会话", "List tasks and sessions")},
		{"/logs", m.Text("跟随输出 · 输入任务或会话编号", "Follow output by task or session ID")},
		{"/run", m.Text("运行单行 Shell 命令", "Run a single shell command")},
		{"/clear", m.Text("清空当前屏幕和输入历史", "Clear the view and input history")},
		{"/help", m.Text("查看使用说明", "Show help")},
		{"/exit", m.Text("退出控制台", "Exit the console")},
	}
	if m.unified {
		options = append(options, option{"/back", m.Text("返回角色选择", "Return to role selection")})
	}
	return options
}

func (m *model) options() []option {
	v := m.input.Value()
	if !strings.HasPrefix(v, "/") {
		return nil
	}
	var out []option
	if prefix, ok := strings.CutPrefix(v, "/devices "); ok {
		for _, d := range m.devices {
			if strings.HasPrefix(d.Name, prefix) {
				var kinds []string
				for _, r := range d.Routes {
					kinds = append(kinds, r.Kind)
				}
				out = append(out, option{"/devices " + d.Name, strings.Join(kinds, m.Text(" · ", " | "))})
			}
		}
	} else if prefix, ok := strings.CutPrefix(v, "/logs "); ok {
		for i := len(m.jobs) - 1; i >= 0; i-- {
			job := m.jobs[i]
			if p.ValidID(job.ID()) && strings.HasPrefix(job.ID(), prefix) {
				out = append(out, option{"/logs " + job.ID(), strings.ReplaceAll(plain(job.State), "\n", " ")})
			}
		}
	} else {
		for _, o := range m.commands() {
			if strings.HasPrefix(o.name, v) {
				out = append(out, o)
			}
		}
	}
	// Keep an exact command or device name selected before longer prefixes.
	// Arrow keys can still deliberately select another completion.
	for i, o := range out {
		if i > 0 && o.name == v {
			copy(out[1:i+1], out[:i])
			out[0] = o
			break
		}
	}
	return out
}

func (m *model) set(s string) {
	m.selected = 0
	m.input.SetValue(s)
	m.input.CursorEnd()
}

func (m *model) reset() {
	m.set("")
	m.draft = ""
	m.pos = len(m.history)
}

func (m *model) submit(line string) tea.Cmd {
	op, arg, _ := strings.Cut(line, " ")
	arg = strings.TrimSpace(arg)
	if !m.lineMode && strings.HasPrefix(op, "/") && op != "/run" && op != "/devices" {
		m.print(m.Text("❯ %s", "> %s"), line)
	}
	switch line {
	case "/id":
		m.reset()
		return m.request(m.Text("读取主控指纹", "Reading controller ID"), control.Command{Action: "id"})
	case "/routes":
		m.reset()
		if m.target.Name == "" {
			m.print("%s", m.Text("请先用 /devices 选择设备", "Select a device with /devices first"))
			return nil
		}
		m.routes = true
		return tea.Quit
	case "/pair":
		m.pair = true
		return tea.Quit
	case "/back":
		if m.unified {
			m.back = true
			return tea.Quit
		}
	case "/lang":
		m.changeLanguage = true
		return tea.Quit
	case "/exit":
		return tea.Quit
	case "/clear":
		m.transcript, m.history = "", nil
		m.reset()
		return nil
	case "/help":
		m.reset()
		for _, o := range m.commands() {
			if m.lineMode && o.name == "/clear" {
				continue
			}
			m.print("  %-10s %s", o.name, o.hint)
		}
		if m.lineMode {
			m.print("%s", m.Text("  /devices 别名  |  /logs 编号  |  按回车直接执行命令", "  /devices NAME  |  /logs ID  |  Enter runs commands directly"))
			return nil
		}
		m.print("%s", m.Text("  每条命令使用独立 Shell。绝对路径请加 /run 前缀。\n  ↑↓ 选择或回看输入 · Tab 补全 · PgUp/PgDn 翻页 · Esc 取消", "  Each command uses a new shell. Prefix absolute paths with /run.\n  Up/Down select or recall | Tab complete | PgUp/PgDn scroll | Esc cancel"))
		return nil
	}
	if op == "/devices" {
		m.reset()
		return m.request(m.Text("读取设备", "Loading devices"), control.Command{Action: "devices", Value: arg})
	}
	if m.target.Name != "" && (line == "/info" || line == "/route") {
		m.reset()
		if line == "/info" {
			m.detail = true
			return m.probe()
		}
		return m.request(m.Text("测试通道", "Checking routes"), control.Command{Action: "route-status", Device: m.target.Name, Pin: m.target.Pin})
	}
	if m.platform == "" && m.health.offline {
		m.print("%s", m.Text("已断开，命令未发送。输入 /info 重试，或 /pair 选择设备。", "Disconnected. Nothing sent. Use /info to retry or /pair to select a device."))
		m.reset()
		return nil
	}
	if m.platform == "" {
		m.print("%s", m.Text("○ 请先用 /devices 选择并核验设备。", "* Use /devices to choose and verify a device first."))
		m.reset()
		return nil
	}
	if !strings.HasPrefix(line, "/") || op == "/run" && arg != "" {
		if op == "/run" {
			line = arg
		}
		if plain(line) != line || strings.ContainsAny(line, "\r\n") {
			m.print("%s", m.Text("请输入一条可显示的单行命令。", "Enter a single printable command."))
			return nil
		}
		return m.run(line)
	}
	m.reset()
	switch line {
	case "/system":
		return m.remote(m.Text("读取系统用量", "Reading system usage"), p.Request{Op: "tools", Name: "system"})
	case "/tasks":
		return m.remote(m.Text("读取任务", "Loading tasks"), p.Request{Op: "list"})
	}
	if op == "/logs" && p.ValidID(arg) {
		return m.follow(arg, 0)
	}
	m.print("%s", m.Text("○ 命令或参数无效。用 /help 查看用法，绝对路径请加 /run 前缀。", "! Invalid command or argument. See /help. Prefix absolute paths with /run."))
	return nil
}

func (m *model) probe() tea.Cmd {
	m.health.epoch++
	m.health.latency = ""
	m.platform, m.route = "", ""
	m.input.Placeholder = m.Text("输入 / 查看命令", "Type / for commands")
	return m.remote(m.Text("核验 ", "Verifying ")+m.target.Name, p.Request{Op: "probe"})
}

// Windows PowerShell uses the OEM code page for redirected output by
// default. Set UTF-8 inside each new shell, leaving the user's console alone.
const psUTF8 = "[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); $OutputEncoding = [Console]::OutputEncoding;\n"

func (m *model) run(line string) tea.Cmd {
	args := []string{"/bin/sh", "-c", line}
	if m.platform == "windows" {
		args = []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psUTF8 + line}
	}
	m.print(m.Text("❯ %s  ›  %s", "> %s  |  %s"), m.target.Name, line)
	m.history = append(m.history, m.input.Value())
	if len(m.history) > 100 {
		m.history = m.history[1:]
	}
	m.reset()
	return m.remote(m.Text("提交任务", "Starting task"), p.Request{Op: "start", Args: args, CloseStdin: true, RequestID: p.NewID()})
}

func (m *model) follow(id string, offset int64) tea.Cmd {
	return m.remote(m.Text("正在接收输出", "Reading output"), p.Request{Op: "read", ID: id, Offset: offset, WaitMS: 1000})
}
