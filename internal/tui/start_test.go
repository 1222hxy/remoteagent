package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

func TestPreference(t *testing.T) {
	t.Setenv("RA_TUI_LANG", "")
	path := filepath.Join(t.TempDir(), "tui.json")
	if pref := loadPreference(path, "", false); pref.Language != "" {
		t.Fatal("expected first-run menu")
	}
	picker := &picker{width: 80, labels: []string{"Chinese", "English", "Legacy"}}
	picker.Update(tea.KeyMsg{Type: tea.KeyDown})
	picker.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !picker.ok || choices[picker.index].mode.Language != English {
		t.Fatal(picker.View())
	}
	picker.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3")})
	pref := choices[picker.index].mode
	if pref.Language != English || !pref.Plain {
		t.Fatal(pref)
	}
	if err := store.Save(path, pref); err != nil {
		t.Fatal(err)
	}
	if got := loadPreference(path, "", false); got != pref {
		t.Fatal(got)
	}
	t.Setenv("RA_TUI_LANG", "en")
	if lang, err := ParseLanguage(""); err != nil || lang != English {
		t.Fatal(lang, err)
	}
	lang, err := ParseLanguage("zh")
	if err != nil || lang != Chinese || loadPreference(path, lang, false).Language != Chinese {
		t.Fatal(lang, err)
	}
	if _, err := ParseLanguage("unknown"); err == nil {
		t.Fatal("accepted invalid language")
	}
}

func TestEnglishUI(t *testing.T) {
	m := newModel(t.Context(), "", English, nil)
	check := func(want string) {
		t.Helper()
		view := m.View()
		if !ascii(view) || !strings.Contains(view, want) || strings.Contains(view, "%!") {
			t.Fatal(view)
		}
	}
	check("Quick start")
	m.set("/devices ")
	typeText(m, "/lang")
	if m.input.Value() != "/lang" {
		t.Fatal(m.input.Value())
	}
	m.set("/")
	check("Select a paired device")
	m.submit("/help")
	check("Show help")
	m.receive(control.Command{}, p.Fail(p.Denied, "无法核验目标机"))
	check("Access denied")
	m.target = config.Device{Name: "box"}
	m.platform = "windows"
	m.system([]byte(`{"cpu_percent":25,"memory":{"used_bytes":1,"total_bytes":10}}`))
	check("Memory")
	m.submit("hostname")
	check("Starting task")
}

func TestLegacyConsole(t *testing.T) {
	id := p.NewID()
	started := 0
	m := newModel(t.Context(), "", English, func(ctx context.Context, q control.Command) p.Response {
		if q.Action == "devices" {
			return p.OK(map[string]any{"devices": []config.Device{{Name: "box", Pin: "pin"}}})
		}
		switch q.Call.Op {
		case "probe":
			return p.OK(map[string]string{"os": "windows", "id": "pin"})
		case "start":
			started++
			if q.Call.Args[len(q.Call.Args)-1] != psUTF8+"hostname" || q.Pin != "pin" {
				t.Fatal(q)
			}
			return p.Response{Status: &p.Status{TaskID: id, State: "running"}}
		case "read":
			return p.Response{Status: &p.Status{TaskID: id, State: "exited", NextOffset: 4, EndOffset: 4, Chunks: []p.Chunk{{Data: []byte("box\n")}}}}
		}
		t.Fatal(q)
		return p.Response{}
	})
	in := strings.NewReader("1\n/help\nhostname\n/lang\n")
	var out strings.Builder
	if err := m.runLines(in, &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if started != 1 || !m.changeLanguage || !ascii(s) || strings.Contains(s, "\x1b") || strings.Contains(s, "%!") || strings.Contains(s, "[y/N]") || !strings.Contains(s, "exited") {
		t.Fatal(s)
	}
}
