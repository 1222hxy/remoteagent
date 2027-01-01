package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"remoteagent/internal/cloud"
	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/version"
)

type deviceChoice struct {
	action, name, code, text string
}

type devicePage struct {
	Language
	ctx                  context.Context
	dir, account, notice string
	saved                []config.Device
	waiting              []cloud.Candidate
	choices              []deviceChoice
	index, width, height int
	loading, moved       bool
	problem              string
	chosen               deviceChoice
}

func (m *devicePage) rebuild() {
	t := m.Text
	old := deviceChoice{}
	if m.index < len(m.choices) {
		old = m.choices[m.index]
	}
	m.choices = nil
	add := func(op, text string) { m.choices = append(m.choices, deviceChoice{action: op, text: text}) }
	for _, h := range m.waiting {
		label := t("等待配对    ", "Waiting     ") + h.Name
		if h.Name == m.account {
			label = t("本机测试    连接另一个窗口", "Local test  Connect the other window")
		}
		m.choices = append(m.choices, deviceChoice{"join", h.Name, h.Code, label})
	}
	for _, d := range m.saved {
		m.choices = append(m.choices, deviceChoice{"open", d.Name, "", t("已配对      ", "Saved       ") + d.Name})
	}
	if m.account == "" {
		add("login", t("登录云端    输入 ChatGPT 登录码", "Sign in     Use a ChatGPT login code"))
	} else {
		add("code", t("输入连接码  使用被控端显示的 6 位数字", "Enter code  Use the host's six digits"))
	}
	add("manual", t("手动连接    仅局域网、SSH 或自建中转", "Manual      LAN, SSH or private relay"))
	add("refresh", t("刷新设备", "Refresh devices"))
	add("back", t("返回首页", "Back"))
	m.index = 0
	if m.moved || old.action == "join" || old.action == "open" {
		for i, c := range m.choices {
			if c.action == old.action && c.name == old.name {
				m.index = i
				return
			}
		}
		// Never silently switch a disappearing selection to another computer.
		m.index = len(m.choices) - 2
		m.moved = true
	}
}

type waitList struct {
	hosts []cloud.Candidate
	err   error
}
type checkAgain struct{}

func (m *devicePage) load() tea.Cmd {
	if m.account == "" || m.loading {
		return nil
	}
	m.loading = true
	parent, dir := m.ctx, m.dir
	return func() tea.Msg {
		ctx, stop := context.WithTimeout(parent, 5*time.Second)
		defer stop()
		hosts, err := cloud.Waiting(ctx, dir)
		return waitList{hosts, err}
	}
}
func (m *devicePage) Init() tea.Cmd { return m.load() }
func (m *devicePage) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = max(2, v.Width), max(1, v.Height)
	case checkAgain:
		return m, m.load()
	case waitList:
		m.loading = false
		m.waiting = v.hosts
		m.problem = ""
		if v.err != nil {
			m.problem = m.pairProblem(v.err.Error())
		}
		m.rebuild()
		return m, tea.Tick(4*time.Second, func(time.Time) tea.Msg { return checkAgain{} })
	case tea.KeyMsg:
		n := len(m.choices)
		switch k := v.String(); k {
		case "esc", "q", "Q", "ctrl+c":
			return m, tea.Quit
		case "up", "k":
			m.index = (m.index + n - 1) % n
			m.moved = true
		case "down", "tab", "j":
			m.index = (m.index + 1) % n
			m.moved = true
		case "r", "R":
			m.chosen = deviceChoice{action: "refresh"}
			return m, tea.Quit
		default:
			if len(k) == 1 && k[0] >= '1' && k[0] <= '9' && int(k[0]-'1') < n {
				m.index = int(k[0] - '1')
			} else if k != "enter" {
				return m, nil
			}
			m.chosen = m.choices[m.index]
			return m, tea.Quit
		}
	}
	return m, nil
}
func (m *devicePage) guide() string {
	t := m.Text
	switch {
	case m.problem != "":
		return m.problem
	case m.notice != "":
		return m.notice
	case len(m.waiting) > 0:
		return t("选中设备后按回车。两边校验串一致时，在被控端确认。", "Press Enter. Compare both screens, then approve on the host.")
	case len(m.saved) > 0:
		return t("选择已配对设备直接连接。添加新设备时，先在被控端按 2 → 1。", "Select a saved device. For a new device choose 2 > 1 on the host.")
	case m.account == "":
		return t("云端连接需每台电脑登录一次。只用局域网可直接选「手动连接」。", "Sign in once on each computer. For offline LAN choose Manual.")
	default:
		return t("等待被控端上线。请在另一台电脑或本机另一窗口按 2 → 1。", "Waiting for a host. Choose 2 > 1 on the other computer or window.")
	}
}
func (m *devicePage) View() string {
	t := m.Text
	w := min(80, max(1, m.width-1))
	line := muted.Render(strings.Repeat(t("─", "-"), w))
	account := t("尚未登录", "Not signed in")
	if m.account != "" {
		account = m.account + t("   ·   每 4 秒刷新", "   |   Auto-refresh 4s")
	}
	rows := []string{" " + accent.Render("RemoteAgent "+version.Current) + t("   /   主控端", "   /   Controller"), line, " " + t("当前设备    ", "This device   ") + account, ""}
	if m.account != "" && m.loading && len(m.waiting) == 0 {
		account = t("正在查找设备…", "Checking for hosts...")
	} else {
		account = t("选择设备或连接方式", "Choose a device or connection")
	}
	rows = append(rows, " "+accent.Render(account))
	visible := min(len(m.choices), max(1, m.height-10))
	first := max(0, m.index-visible+1)
	for i := first; i < first+visible; i++ {
		s := fmt.Sprintf("%d   %s", i+1, m.choices[i].text)
		if i == m.index {
			s = selected.Render(t(" ❯ ", " > ") + s)
		} else {
			s = "   " + s
		}
		rows = append(rows, s)
	}
	note := strings.Split(ansi.Hardwrap(plain(m.guide()), max(1, w-2), true), "\n")
	rows = append(rows, "")
	for _, s := range note[:min(3, len(note))] {
		if m.notice != "" || m.problem != "" {
			s = accent.Render(s)
		}
		rows = append(rows, " "+s)
	}
	rows = append(rows, line, muted.Render(t(" ↑↓ 选择   回车确定   数字直达   R 刷新   Esc / Ctrl+C 返回", " Up/Down select   Enter confirm   R refresh   Esc back")))
	for i, s := range rows {
		rows[i] = ansi.Truncate(s, w, "")
	}
	return strings.Join(rows[:min(m.height, len(rows))], "\n")
}

func (w wizard) chooseDevice(send sender, notice string) (deviceChoice, error) {
	ctx, stop := context.WithCancel(w.ctx)
	defer stop()
	m := &devicePage{Language: w.Language, ctx: ctx, dir: w.dir, notice: notice, width: 80, height: 24}
	r := send(ctx, control.Command{Action: "devices"})
	if r.Error != nil {
		return deviceChoice{}, r.Error
	}
	var data struct{ Devices []config.Device }
	if err := json.Unmarshal(r.Data, &data); err != nil {
		return deviceChoice{}, err
	}
	m.saved = data.Devices
	if a, err := cloud.LoadAccount(w.dir); err == nil {
		m.account = a.Name
	}
	m.rebuild()
	if w.simple {
		if cmd := m.load(); cmd != nil {
			m.Update(cmd())
		}
		labels := make([]string, len(m.choices))
		for i, c := range m.choices {
			labels[i] = c.text
		}
		i := w.choose(w.Text("连接设备", "Connect"), labels, m.guide())
		if i >= 0 {
			return m.choices[i], nil
		}
		return deviceChoice{}, nil
	}
	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithAltScreen()).Run()
	return m.chosen, err
}

func (w wizard) controllerMenu(send sender) (string, string) {
	var notice string
	for w.ctx.Err() == nil {
		choice, err := w.chooseDevice(send, notice)
		if err != nil {
			return "", err.Error()
		}
		notice = ""
		var name string
		switch choice.action {
		case "open":
			return choice.name, ""
		case "refresh":
			continue
		case "login":
			if _, err := w.signIn(false); err != nil {
				notice = w.pairProblem(err.Error())
			}
		case "join", "code":
			name, notice = w.pairSignedIn(send, choice)
		case "manual":
			name, notice = w.pairManual(send)
		default:
			return "", ""
		}
		if name != "" {
			return name, notice
		}
	}
	return "", ""
}

func (l Language) pairProblem(s string) string {
	switch {
	case strings.Contains(s, "Sign in again"):
		return l.Text("设备登录已失效。返回首页按 5 重新登录。", "Sign-in expired. Return home and press 5 to sign in again.")
	case strings.Contains(s, "/v3/pair/") || s == context.DeadlineExceeded.Error():
		return l.Text("暂时连不上云端。请检查网络后重试，或选「手动连接」使用局域网。", "Cloud unavailable. Check your network and retry, or choose Manual for LAN.")
	}
	zh, en, ok := strings.Cut(s, " / ")
	if ok && !ascii(zh) && ascii(en) {
		return l.Text(plain(zh), en)
	}
	return plain(s)
}
