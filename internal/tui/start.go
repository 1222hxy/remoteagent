package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"remoteagent/internal/cloud"
	"remoteagent/internal/store"
	"remoteagent/internal/version"
)

type preference struct {
	Language Language `json:"language"`
	Plain    bool     `json:"plain"`
}

func loadPreference(path string, lang Language, lineMode bool) preference {
	if lang != "" || lineMode {
		if lang == "" {
			lang = Chinese
		}
		return preference{lang, lineMode}
	}
	var p preference
	if store.Load(path, &p) != nil || (p.Language != English && p.Language != Chinese) {
		return preference{}
	}
	return p
}

func Run(ctx context.Context, dir, name string, lang Language, lineMode bool, send sender, host HostRunner, update UpdateFunc) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer consoleSession()()
	path := filepath.Join(dir, "tui.json")
	pref := loadPreference(path, lang, lineMode)
	vt := supportsVT()
	atHome := host != nil && name == ""
	var updates *updateCenter
	if host != nil {
		updates = startUpdates(ctx, dir, update)
		defer updates.close()
	}
	// The host clears token variables before starting jobs. Keep the original
	// values available to the wizard when switching roles in this window.
	var hostTokens map[string]string
	if host != nil {
		hostTokens = make(map[string]string)
		for _, key := range hostTokenEnv {
			hostTokens[key] = os.Getenv(key)
		}
	}
	if host != nil && pref.Language == "" {
		pref.Language = Chinese
	}
	choose := pref.Language == ""
	var notice string
	for ctx.Err() == nil {
		if choose {
			next, err := pick(ctx, pref, vt)
			if err != nil {
				return err
			}
			if next.Language == "" {
				if host == nil {
					return nil
				}
				atHome = true
			} else {
				pref = next
				if store.Save(path, pref) != nil {
					notice = pref.Language.Text("无法保存偏好，本次选择仅在当前窗口有效。", "Could not save preference. Using it for this window only.")
				}
			}
			choose = false
		}
		simple := !vt || pref.Plain
		w := wizard{Language: pref.Language, ctx: ctx, dir: dir, simple: simple, hostTokens: hostTokens, updates: updates}
		t := pref.Language.Text
		if atHome {
			login := t("云端登录  使用 ChatGPT 六位码", "Cloud login   Use a ChatGPT code")
			if account, err := cloud.LoadAccount(dir); err == nil {
				login = t("云端账户  ", "Cloud account   ") + account.Name
			}
			home := picker{home: true, title: t("选择这台电脑的角色", "Choose this computer's role"), labels: []string{
				t("连接设备    主控端 · 选择设备或输入连接码", "Connect        Select a device or enter its code"),
				t("允许连接    被控端 · 等待主控或启动 ChatGPT MCP", "Allow access   Wait for a controller or start ChatGPT MCP"),
				t("语言与兼容模式 / Language", "Language and console mode"),
				t("更新中心  下载、自动更新与更新日志", "Updates      Download, auto-update and changelog"),
				login,
				t("退出", "Quit"),
			}, refresh: func() string {
				return strings.TrimSpace(updates.state().summary(pref.Language) + "\n" + notice)
			}}
			idx, err := home.run(ctx, simple)
			notice = ""
			if err != nil {
				return err
			}
			switch idx {
			case 0:
				name, notice = w.controllerMenu(send)
				if name == "" {
					continue
				}
				atHome = false
			case 1:
				if err := w.hostConsole(host); err != nil {
					notice = w.pairProblem(err.Error())
				}
				continue
			case 2:
				choose = true
				continue
			case 4:
				if account, err := cloud.LoadAccount(dir); err == nil {
					if w.choose(login, []string{t("返回", "Back"), t("重新登录", "Sign in again")}, t("如需撤销登录，在 ChatGPT 中要求 RemoteAgent 撤销此设备。重新登录会替换本地凭据。", "Ask RemoteAgent in ChatGPT to revoke this device. Signing in again replaces the local credential.")+" "+account.Name) != 1 {
						continue
					}
				}
				if a, e := w.signIn(true); e != nil {
					notice = e.Error()
				} else if a.Name != "" {
					notice = t("已登录 ", "Signed in as ") + a.Name
				}
				continue
			case 3:
				if err := updates.menu(ctx, simple, pref.Language); err != nil {
					return err
				}
				continue
			default:
				return nil
			}
		}
		sessionCtx, leave := context.WithCancel(ctx)
		m := newModel(sessionCtx, name, pref.Language, send)
		m.unified = host != nil
		if notice != "" {
			m.print("%s", notice)
			notice = ""
		}
		var err error
		if simple {
			err = m.runLines(os.Stdin, os.Stdout)
		} else {
			_, err = tea.NewProgram(m, tea.WithContext(sessionCtx), tea.WithAltScreen()).Run()
		}
		leave()
		if err != nil {
			return err
		}
		name = m.target.Name
		switch {
		case m.changeLanguage:
			choose = true
		case m.back:
			atHome = true
		case m.devicesBack:
			name, notice = w.controllerMenu(send)
			atHome = name == ""
		case m.pair:
			if next, msg := w.controllerMenu(send); next != "" || msg != "" {
				if next != "" {
					name = next
				}
				notice = msg
			}
			if name == "" && host != nil {
				atHome = true
			}
		case m.routes:
			notice = w.configureRoutes(m.target, send)
		default:
			return nil
		}
	}
	return nil
}

type picker struct {
	index, width, height int
	ok                   bool
	title, note          string
	labels               []string
	refresh              func() string
	home, pages          bool
	page                 int
}

var choices = []struct {
	label string
	mode  preference
}{
	{"中文 (Chinese)", preference{Chinese, false}},
	{"English (ASCII)", preference{English, false}},
	{"English (legacy console, no ANSI)", preference{English, true}},
	{"中文（逐行兼容模式）", preference{Chinese, true}},
}

func pick(ctx context.Context, current preference, vt bool) (preference, error) {
	p := &picker{title: "选择语言 / Language", note: "记住本次选择 / Change later with /lang"}
	for i, c := range choices {
		if c.mode == current {
			p.index = i
		}
		p.labels = append(p.labels, c.label)
	}
	if !vt || current.Plain {
		p.title = "Language / Console mode"
		p.labels[0] = "中文 (Chinese)"
		p.note = "Change later with /lang"
		if !vt {
			p.note = "Full screen unavailable. Using line mode."
		}
	}
	idx, err := p.run(ctx, !vt || current.Plain)
	if err != nil || idx < 0 {
		return preference{}, err
	}
	return choices[idx].mode, nil
}

func menu(ctx context.Context, simple bool, title string, labels []string, note string) (int, error) {
	p := &picker{title: title, labels: labels, note: note}
	return p.run(ctx, simple)
}

func (m *picker) run(ctx context.Context, simple bool) (int, error) {
	m.width, m.height = 80, 24
	if m.refresh != nil {
		m.note = m.refresh()
	}
	if simple {
		fmt.Println("\nRemoteAgent | " + m.title)
		for i, label := range m.labels {
			fmt.Printf("  %d. %s\n", i+1, label)
		}
		if m.note != "" {
			fmt.Println(plain(m.note))
		}
		if m.refresh != nil {
			stop := m.watchNote(ctx, os.Stdout)
			defer stop()
		}
		w := wizard{ctx: ctx, simple: true}
		for ctx.Err() == nil {
			if len(m.labels) == 1 {
				fmt.Print("1 / Q > ")
			} else {
				fmt.Printf("1-%d / Q > ", len(m.labels))
			}
			v, ok, err := w.input("", "", visibleText)
			if err != nil {
				return -1, err
			}
			if !ok {
				if m.home {
					continue
				}
				return -1, nil
			}
			if strings.EqualFold(v, "q") {
				return -1, nil
			}
			if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= len(m.labels) {
				return n - 1, nil
			}
		}
		return -1, ctx.Err()
	}
	if _, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithAltScreen()).Run(); err != nil {
		return -1, err
	}
	if !m.ok {
		return -1, nil
	}
	return m.index, nil
}

type refreshNote struct{}

// Keep line-mode connection notices current even while Scan waits for input.
// Only print changed lines so static addresses and fingerprints stay put.
func (m *picker) watchNote(parent context.Context, out io.Writer) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		previous := strings.Split(plain(m.note), "\n")
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				next := strings.Split(plain(m.refresh()), "\n")
				for i, line := range next {
					if line != "" && (i >= len(previous) || line != previous[i]) {
						fmt.Fprintln(out, "\n"+line)
					}
				}
				previous = next
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (m *picker) Init() tea.Cmd {
	if m.refresh == nil {
		return nil
	}
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return refreshNote{} })
}

func (m *picker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case refreshNote:
		next := m.refresh()
		if next != m.note {
			m.page = 0
		}
		m.note = next
		return m, m.Init()
	case tea.WindowSizeMsg:
		m.width, m.height = max(2, v.Width), max(1, v.Height)
		m.page = 0
	case tea.KeyMsg:
		n := len(m.labels)
		switch key := v.String(); key {
		case "esc", "ctrl+c":
			if m.home {
				m.index = 0
				return m, nil
			}
			return m, tea.Quit
		case "q", "Q":
			return m, tea.Quit
		case "up":
			m.index = (m.index + n - 1) % n
		case "down", "tab":
			m.index = (m.index + 1) % n
		case "pgdown", "right":
			if m.pages {
				m.page++
			}
		case "pgup", "left":
			if m.pages {
				m.page = max(0, m.page-1)
			}
		case "enter":
			m.ok = true
			return m, tea.Quit
		default:
			if len(key) == 1 && key[0] >= '1' && key[0] <= '9' && int(key[0]-'1') < n {
				m.index = int(key[0] - '1')
				m.ok = true
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

func (m *picker) View() string {
	title := " RemoteAgent v" + version.Current + " "
	width := max(len(title)+6, min(74, m.width-1))
	border := func(label string) string {
		return accent.Render("+--" + label + strings.Repeat("-", width-4-len(label)) + "+")
	}
	row := func(s string) string {
		s = ansi.Truncate(s, width-2, "...")
		return accent.Render("|") + s + strings.Repeat(" ", max(0, width-2-ansi.StringWidth(s))) + accent.Render("|")
	}
	rows := []string{border(title), row(""), row("   " + m.title), row("")}
	visible := min(len(m.labels), max(1, m.height-9))
	first := max(0, m.index-visible+1)
	for i := first; i < first+visible; i++ {
		label := fmt.Sprintf("%d. %s", i+1, m.labels[i])
		if i == m.index {
			rows = append(rows, row(selected.Render(" > "+label)))
		} else {
			rows = append(rows, row("   "+label))
		}
	}
	rows = append(rows, row(""), border(""))
	help := " Up/Down + Enter  |  Esc / Q"
	if !ascii(m.title) {
		help = " ↑↓ 选择   回车确定   数字直达   Esc / Ctrl+C 返回"
	}
	if m.home {
		help = " Up/Down select   Enter confirm   Q quit"
		if !ascii(m.title) {
			help = " ↑↓ 选择   回车确定   数字直达   Q 退出"
		}
	}
	if m.pages {
		help += "  |  PgUp/Dn"
	}
	rows = append(rows, muted.Render(help))
	if m.note != "" {
		note := ansi.Hardwrap(plain(m.note), max(1, m.width-1), true)
		if m.pages {
			lines := strings.Split(note, "\n")
			size := max(1, m.height-len(rows)-2)
			pages := (len(lines) + size - 1) / size
			m.page = min(m.page, pages-1)
			start := m.page * size
			if pages > 1 {
				rows[len(rows)-1] = muted.Render(fmt.Sprintf(" PgUp/Dn  %d/%d  |  Esc / Q", m.page+1, pages))
			}
			note = strings.Join(lines[start:min(start+size, len(lines))], "\n")
		}
		rows = append(rows, "", note)
	}
	for i, s := range rows {
		if !strings.Contains(s, "\n") {
			rows[i] = ansi.Truncate(s, m.width-1, "")
		}
	}
	return strings.Join(rows, "\n")
}
