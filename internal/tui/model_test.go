package tui

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	p "remoteagent/internal/protocol"
)

func key(m *model, typ tea.KeyType) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: typ})
	return cmd
}

func typeText(m *model, value string) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)})
	return cmd
}

func TestExactCompletionWins(t *testing.T) {
	m := newModel(t.Context(), "", Chinese, func(context.Context, control.Command) p.Response {
		return p.OK(nil)
	})
	m.target = config.Device{Name: "lab"}
	m.devices = []config.Device{{Name: "lab-2"}, m.target}
	typeText(m, "/devices lab")
	if got := m.options(); len(got) != 2 || got[0].name != "/devices lab" || got[1].name != "/devices lab-2" {
		t.Fatal(got)
	}
	m.reset()
	typeText(m, "/route")
	cmd := key(m, tea.KeyEnter)
	if m.routes || cmd == nil || cmd().(result).q.Action != "route-status" {
		t.Fatal("Enter on /route must test the route, not open configuration")
	}
	m.cancel()
	m.busy, m.cancel = "", nil
	typeText(m, "/route")
	key(m, tea.KeyDown)
	key(m, tea.KeyEnter)
	if !m.routes {
		t.Fatal("explicit selection of /routes was lost")
	}
}

func TestConsole(t *testing.T) {
	id := p.NewID()
	pin := strings.Repeat("b", 64)
	code := 7
	data := []byte("中文\x1b[2J\x1b]0;title\x07\n")
	var calls []string
	m := newModel(t.Context(), "", Chinese, func(ctx context.Context, q control.Command) p.Response {
		if q.Action == "devices" {
			return p.OK(map[string]any{"devices": []config.Device{{Name: "other"}, {Name: "box", Pin: pin}}})
		}
		if q.Device != "box" || q.Pin != pin {
			t.Fatalf("wrong device %+v", q)
		}
		calls = append(calls, q.Call.Op)
		switch q.Call.Op {
		case "probe":
			return p.OK(map[string]string{"id": pin, "os": "linux", "hostname": "test"})
		case "start":
			if !p.ValidID(q.Call.RequestID) || !q.Call.CloseStdin || !slices.Equal(q.Call.Args, []string{"/bin/sh", "-c", "echo hello"}) {
				t.Fatalf("bad start %+v", q)
			}
			return p.Response{Status: &p.Status{TaskID: id, State: "running"}}
		case "read":
			if q.Call.ID != id {
				t.Fatal("wrong task")
			}
			s := &p.Status{TaskID: id, State: "exited", ExitCode: &code, NextOffset: int64(len(data)), EndOffset: int64(len(data))}
			switch q.Call.Offset {
			case 0:
				s.NextOffset = 2
			case 2:
			default:
				t.Fatal("bad offset")
			}
			s.Chunks = []p.Chunk{{Stream: "stdout", Data: data[q.Call.Offset:s.NextOffset]}}
			return p.Response{Status: s}
		}
		t.Fatalf("unexpected %+v", q)
		return p.Response{}
	})
	m.Update(m.Init()())
	key(m, tea.KeyDown)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	_, probe := m.Update(key(m, tea.KeyEnter)())
	m.Update(probe())
	if m.platform != "linux" {
		t.Fatal(m.View())
	}
	typeText(m, "echo hello")
	cmd := key(m, tea.KeyEnter)
	for i := 0; i < 3; i++ {
		if cmd == nil {
			t.Fatal(m.View())
		}
		_, cmd = m.Update(cmd())
	}
	if cmd != nil || !slices.Equal(calls, []string{"probe", "start", "read", "read"}) {
		t.Fatal(calls)
	}
	v := m.View()
	if !strings.Contains(v, "中文") || strings.Contains(v, "\x1b[2J") || strings.Contains(v, "title") || !strings.Contains(v, "exit 7") {
		t.Fatal(v)
	}
	key(m, tea.KeyUp)
	if m.input.Value() != "echo hello" {
		t.Fatal("missing history")
	}
	key(m, tea.KeyEsc)
	typeText(m, "/lo")
	key(m, tea.KeyTab)
	if opts := m.options(); len(opts) != 1 || opts[0].name != "/logs "+id {
		t.Fatal(opts)
	}
}

func TestStopWaiting(t *testing.T) {
	id := p.NewID()
	for _, op := range []string{"start", "read"} {
		t.Run(op, func(t *testing.T) {
			m := newModel(t.Context(), "", Chinese, func(ctx context.Context, q control.Command) p.Response {
				if ctx.Err() == nil {
					t.Fatal("not canceled")
				}
				return p.Response{Status: &p.Status{TaskID: id, State: "running"}}
			})
			cmd := m.remote("等待", p.Request{Op: op, ID: id})
			key(m, tea.KeyEsc)
			if _, again := m.Update(cmd()); again != nil || m.busy != "" || !strings.Contains(m.View(), "/logs "+id) {
				t.Fatal(m.View())
			}
		})
	}
}

func TestVerifiedSelectionAndExecution(t *testing.T) {
	m := newModel(t.Context(), "", Chinese, nil)
	m.set("hostname")
	if key(m, tea.KeyEnter) != nil {
		t.Fatal("ran before selection")
	}
	m.receive(control.Command{Action: "remote", Pin: "expected", Call: p.Request{Op: "probe"}}, p.OK(map[string]string{"id": "different", "os": "windows"}))
	if m.platform != "" {
		t.Fatal("accepted wrong fingerprint")
	}
	m.target = config.Device{Name: "box"}
	m.platform = "windows"
	for _, line := range []string{"/unknown", "echo hi\nwhoami", "echo \x1b[2J"} {
		if m.submit(line) != nil {
			t.Fatal("invalid command sent to shell")
		}
	}
	m.set("hostname")
	m.send = func(ctx context.Context, q control.Command) p.Response {
		if !slices.Equal(q.Call.Args, []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psUTF8 + "hostname"}) {
			t.Fatal(q.Call.Args)
		}
		return p.Uncertain(q.Call.RequestID)
	}
	res := key(m, tea.KeyEnter)().(result)
	if _, cmd := m.Update(res); cmd != nil || !strings.Contains(m.transcript, res.q.Call.RequestID) {
		t.Fatal(m.transcript)
	}
}

func TestLayout(t *testing.T) {
	m := newModel(t.Context(), "", Chinese, nil)
	m.print("一行中文")
	for _, size := range [][2]int{{80, 24}, {40, 15}, {15, 6}, {1, 1}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, v := range []string{"", "/", "/dev", strings.Repeat("中", 100)} {
			m.set(v)
			lines := strings.Split(m.View(), "\n")
			if len(lines) > size[1] {
				t.Fatal(size, lines)
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > size[0] {
					t.Fatal(size, line)
				}
			}
		}
	}
}
