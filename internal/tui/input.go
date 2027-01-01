package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// Keep Ctrl+C in the foreground input loop. In particular, ReadPassword on
// Windows re-enables processed input, which cancels the process context while
// the password reader can still be waiting for Enter.
type fieldKind int

const (
	visibleText fieldKind = iota
	secretText
	shortCode
	longCode
)

type inputPage struct {
	Language
	title, note, problem string
	kind                 fieldKind
	edit                 textinput.Model
	width                int
	accepted, simple     bool
}

func newInput(lang Language, title, note string, kind fieldKind) *inputPage {
	e := textinput.New()
	e.Prompt = " > "
	e.Width = 64
	e.Cursor.SetMode(cursor.CursorStatic)
	e.Focus()
	if kind != visibleText {
		e.EchoMode = textinput.EchoPassword
		e.EchoCharacter = '*'
	}
	return &inputPage{Language: lang, title: title, note: note, kind: kind, edit: e, width: 80}
}

func (m *inputPage) Init() tea.Cmd { return nil }
func (m *inputPage) value() string {
	s := strings.TrimSpace(m.edit.Value())
	if m.kind == longCode || m.kind == shortCode {
		s = strings.Join(strings.Fields(s), "")
	}
	return s
}
func (m *inputPage) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(2, k.Width)
		m.edit.Width = max(1, min(56, m.width-16))
		return m, nil
	case tea.KeyMsg:
		switch k.Type {
		case tea.KeyCtrlC, tea.KeyEsc, tea.KeyCtrlD:
			m.edit.Reset()
			m.accepted = false
			return m, tea.Quit
		case tea.KeyEnter:
			s := m.value()
			if m.kind == shortCode && s != "" && (len(s) != 6 || strings.Trim(s, "0123456789") != "") {
				m.problem = m.Text("请输入 6 位数字，按 Esc 或 Ctrl+C 返回。", "Enter six digits. Esc or Ctrl+C to go back.")
				m.edit.Reset()
				if m.simple {
					fmt.Print("\r\n", m.problem, "\r\n > ")
				}
				return m, nil
			}
			m.accepted = true
			return m, tea.Quit
		}
		m.problem = ""
		if m.simple {
			switch k.Type {
			case tea.KeyRunes, tea.KeySpace, tea.KeyBackspace, tea.KeyCtrlH, tea.KeyCtrlU, tea.KeyCtrlV:
			default:
				return m, nil
			}
		}
	}
	var before string
	if m.simple {
		before = m.edit.Value()
	}
	var cmd tea.Cmd
	m.edit, cmd = m.edit.Update(msg)
	if m.simple {
		// Legacy consoles have no ANSI cursor addressing. Append and erase only.
		after := m.edit.Value()
		if m.kind != visibleText {
			before = strings.Repeat("*", len([]rune(before)))
			after = strings.Repeat("*", len([]rune(after)))
		}
		if strings.HasPrefix(after, before) {
			fmt.Print(plain(after[len(before):]))
		} else if strings.HasPrefix(before, after) {
			fmt.Print(strings.Repeat("\b \b", ansi.StringWidth(before[len(after):])))
		}
	}
	return m, cmd
}
func (m *inputPage) View() string {
	if m.simple {
		return ""
	}
	w := max(1, min(76, m.width-1))
	rule := muted.Render(strings.Repeat(m.Text("─", "-"), w))
	rows := []string{accent.Render(" " + m.title), rule}
	if m.note != "" {
		rows = append(rows, " "+plain(m.note), "")
	}
	line := m.edit.View()
	if m.kind == shortCode {
		line += muted.Render(fmt.Sprintf("  %d / 6", len([]rune(m.value()))))
	}
	rows = append(rows, line, "", accent.Render(m.problem), rule, muted.Render(m.Text(" 回车确认    Ctrl+U 清空    Esc / Ctrl+C 返回", " Enter confirm    Ctrl+U clear    Esc / Ctrl+C back")))
	for i, s := range rows {
		rows[i] = ansi.Hardwrap(s, w, true)
	}
	return strings.Join(rows, "\n")
}

func runPage(ctx context.Context, m tea.Model, simple bool) error {
	opt := tea.WithAltScreen()
	if simple {
		restore, err := plainKeys()
		if err != nil {
			return err
		}
		defer restore()
		opt = tea.WithoutRenderer()
	}
	_, err := tea.NewProgram(m, tea.WithContext(ctx), opt).Run()
	return err
}
func (w wizard) input(title, note string, kind fieldKind) (string, bool, error) {
	m := newInput(w.Language, title, note, kind)
	m.simple = w.simple
	if w.simple {
		if title != "" {
			fmt.Println("\n" + title)
		}
		if note != "" {
			fmt.Println(plain(note))
		}
		if title != "" {
			fmt.Print(w.Text("回车确定，Esc / Ctrl+C 返回 > ", "Enter to confirm, Esc / Ctrl+C to go back > "))
		}
		defer fmt.Println()
	}
	if err := runPage(w.ctx, m, w.simple); err != nil {
		return "", false, err
	}
	return m.value(), m.accepted, nil
}
func (w wizard) ask(title string) string {
	value, _, _ := w.input(title, "", visibleText)
	return value
}
