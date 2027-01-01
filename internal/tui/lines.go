package tui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"remoteagent/internal/version"
)

// The legacy console consumes keys without a renderer while a request runs.
// Wait for the outstanding receipt before reading the next command.
type lineRequest struct {
	m   *model
	cmd tea.Cmd
	out io.Writer
}

func (r *lineRequest) Init() tea.Cmd { return r.cmd }
func (r *lineRequest) View() string  { return "" }
func (r *lineRequest) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.KeyMsg:
		if (v.Type == tea.KeyCtrlC || v.Type == tea.KeyEsc) && r.m.cancel != nil {
			r.m.Update(v)
		}
	case result:
		_, next := r.m.Update(v)
		r.m.flushLines(r.out, next != nil)
		if next == nil {
			return r, tea.Quit
		}
		return r, next
	}
	return r, nil
}

func (m *model) flushLines(out io.Writer, more bool) {
	if m.transcript == "" {
		return
	}
	n := len(m.transcript)
	if more {
		// A remote read can end in the middle of a UTF-8 character.
		start := n - 1
		for start > 0 && n-start < utf8.UTFMax && !utf8.RuneStart(m.transcript[start]) {
			start--
		}
		if !utf8.FullRuneInString(m.transcript[start:]) {
			n = start
		}
	}
	fmt.Fprint(out, plain(m.transcript[:n]))
	m.transcript = m.transcript[n:]
}

// Reuse the same requests and identity checks without ANSI or an alternate screen.
func (m *model) runLines(in io.Reader, out io.Writer) error {
	m.lineMode = true
	fmt.Fprintln(out, "RemoteAgent v"+version.Current+m.Text(" | 逐行模式 | /help 帮助 | /exit 退出", " | Line mode | /help for commands | /exit to quit"))
	if m.unified {
		fmt.Fprintln(out, m.Text("/pair 设备 | /route 延迟 | Ctrl+C 停止等待 | /back 首页", "/pair devices | /route latency | Ctrl+C stop waiting | /back home"))
	}
	scanner := bufio.NewScanner(in)
	interactive := in == os.Stdin
	w := wizard{Language: m.Language, ctx: m.ctx, simple: true}
	cmd := m.Init()
	for {
		m.flushLines(out, cmd != nil)
		if m.ctx.Err() != nil {
			return nil
		}
		if cmd != nil {
			if interactive {
				if err := runPage(m.ctx, &lineRequest{m, cmd, out}, true); err != nil {
					return err
				}
				cmd = nil
			} else {
				_, cmd = m.Update(cmd())
			}
			continue
		}
		picking := m.input.Value() == "/devices "
		if picking {
			for i, d := range m.options() {
				fmt.Fprintf(out, "  %d. %s  %s\n", i+1, d.name, d.hint)
			}
			m.reset()
			fmt.Fprint(out, m.Text("设备编号或 /help > ", "Device number or /help > "))
		} else {
			label := m.target.Name
			if m.platform != "" {
				label += " " + m.shell()
			} else if m.health.offline {
				label += m.Text(" 已断开 /info 重试", " Offline /info retry")
			}
			fmt.Fprint(out, label+"> ")
		}
		var line string
		if interactive {
			value, ok, err := w.input("", "", visibleText)
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, m.Text("已取消输入。用 /back 返回或 /exit 退出。", "Input cancelled. Use /back or /exit."))
				continue
			}
			line = value
		} else {
			if !scanner.Scan() {
				return scanner.Err()
			}
			line = strings.TrimSpace(scanner.Text())
		}
		if picking {
			if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(m.devices) {
				line = "/devices " + m.devices[n-1].Name
			} else if !strings.HasPrefix(line, "/") {
				m.set("/devices ")
				continue
			}
		}
		switch line {
		case "":
			continue
		case "/exit", "/lang", "/pair", "/back":
			if line == "/back" && !m.unified {
				continue
			}
			m.submit(line)
			return nil
		case "/routes":
			if m.submit(line) != nil {
				return nil
			}
			continue
		case "/":
			line = "/help"
		}
		if plain(line) != line {
			fmt.Fprintln(out, m.Text("输入包含不可显示的字符", "Input contains non-printable characters"))
			continue
		}
		m.set(line)
		cmd = m.submit(line)
	}
}
