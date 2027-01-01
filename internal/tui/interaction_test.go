package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"remoteagent/internal/config"
	"remoteagent/internal/control"
	p "remoteagent/internal/protocol"
)

func TestInputCancellation(t *testing.T) {
	for _, kind := range []fieldKind{visibleText, secretText, shortCode, longCode} {
		for _, cancel := range []tea.KeyType{tea.KeyCtrlC, tea.KeyEsc} {
			m := newInput(Chinese, "测试", "", kind)
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("123456")})
			if kind != visibleText && strings.Contains(m.View(), "123456") {
				t.Fatal("secret echoed")
			}
			_, cmd := m.Update(tea.KeyMsg{Type: cancel})
			if cmd == nil || m.accepted || m.value() != "" {
				t.Fatal("partial input was retained")
			}
		}
	}
	m := newInput(Chinese, "验证码", "", shortCode)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1234567")})
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || m.accepted || m.problem == "" {
		t.Fatal("invalid code submitted")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("001 234"), Paste: true})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.accepted || m.value() != "001234" {
		t.Fatal("failed to paste code")
	}
}

func TestCtrlCStaysInteractive(t *testing.T) {
	home := picker{home: true, labels: []string{"connect", "exit"}, index: 1}
	if _, cmd := home.Update(tea.KeyMsg{Type: tea.KeyCtrlC}); cmd != nil || home.index != 0 {
		t.Fatal("Ctrl+C exited home")
	}
	m := newModel(t.Context(), "box", Chinese, func(ctx context.Context, q control.Command) p.Response {
		if ctx.Err() == nil {
			t.Fatal("wait was not cancelled")
		}
		return p.Fail(p.Unreachable, "cancelled")
	})
	m.unified = true
	m.target = config.Device{Name: "box", Pin: "key"}
	m.platform = "windows"
	typeText(m, "draft")
	for range 2 {
		if key(m, tea.KeyCtrlC) != nil || m.input.Value() != "" {
			t.Fatal("Ctrl+C should never quit the controller")
		}
	}
	cmd := m.follow(p.NewID(), 0)
	key(m, tea.KeyCtrlC)
	m.Update(cmd())
	if m.cancel != nil || m.busy != "" || m.platform == "" {
		t.Fatal("Ctrl+C left the input blocked")
	}
	key(m, tea.KeyEnter)
	if m.input.Value() != "/" {
		t.Fatal("empty Enter did not open the menu")
	}
	key(m, tea.KeyEsc)
	if key(m, tea.KeyEsc) == nil || !m.devicesBack {
		t.Fatal("Esc did not navigate back")
	}
}

func TestConnectionStatusFollowsPinnedDevice(t *testing.T) {
	delay := int64(18)
	reply := p.OK(map[string]string{"id": "pin", "os": "windows"})
	reply.Route, reply.Mode, reply.LatencyMS = "lan", "direct", &delay
	m := newModel(t.Context(), "box", Chinese, func(ctx context.Context, q control.Command) p.Response {
		if q.Call.Op != "probe" || q.Device != "box" || q.Pin != "pin" {
			t.Fatal("unexpected background request", q)
		}
		return reply
	})
	m.target = config.Device{Name: "box", Pin: "pin"}
	m.Update(m.probe()())
	if !strings.Contains(m.View(), "18 ms") || !strings.Contains(m.View(), "●") {
		t.Fatal(m.View())
	}
	old := m.ping()()
	m.receive(control.Command{Action: "remote", Call: p.Request{Op: "start"}}, p.Fail(p.Unreachable, "offline"))
	m.Update(old)
	if s := m.View(); strings.Contains(s, "18 ms") || strings.Contains(s, "●") || !strings.Contains(s, "已断开") {
		t.Fatal(s)
	}
	if m.submit("hostname") != nil || !strings.Contains(m.View(), "未发送") {
		t.Fatal("queued command while offline")
	}
	m.set("draft")
	delay = 0
	m.Update(m.ping()())
	if !strings.Contains(m.View(), "<1 ms") || m.platform != "windows" || m.input.Value() != "draft" {
		t.Fatal(m.View())
	}
	reply = p.Fail(p.Unreachable, "offline")
	m.Update(m.ping()())
	if m.platform != "" || m.route != "" || m.health.latency != "" {
		t.Fatal("kept stale route after failed probe")
	}
	reply = p.OK(map[string]string{"id": "other", "os": "windows"})
	m.Update(m.ping()())
	if !m.health.offline {
		t.Fatal("trusted changed host")
	}
}
