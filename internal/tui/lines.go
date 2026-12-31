package tui

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"remoteagent/internal/version"
)

// Reuse the same requests and identity checks without raw
// input, cursor movement, color codes or a second screen buffer.
func (m *model) runLines(in io.Reader, out io.Writer) error {
	m.lineMode = true
	fmt.Fprintln(out, "RemoteAgent v"+version.Current+m.Text(" | 逐行模式 | /help 帮助 | /exit 退出", " | Line mode | /help for commands | /exit to quit"))
	if m.unified {
		fmt.Fprintln(out, m.Text("/id 主控指纹 | /pair 配对 | /routes 通道 | /back 切换角色", "/id fingerprint | /pair add device | /routes settings | /back switch roles"))
	}
	scanner := bufio.NewScanner(in)
	cmd := m.Init()
	for {
		if m.transcript != "" {
			// A remote read can end in the middle of a UTF-8 character.
			n := len(m.transcript)
			if cmd != nil {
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
		if m.ctx.Err() != nil {
			return nil
		}
		if cmd != nil {
			_, cmd = m.Update(cmd())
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
			fmt.Fprint(out, m.target.Name+"> ")
		}
		if !scanner.Scan() {
			return scanner.Err()
		}
		line := strings.TrimSpace(scanner.Text())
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
