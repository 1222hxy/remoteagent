package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"remoteagent/internal/cloud"
	"remoteagent/internal/config"
)

func TestLocalPairingPicker(t *testing.T) {
	m := &devicePage{Language: Chinese, account: "pc-12345678", width: 80, height: 24}
	m.rebuild()
	if !strings.Contains(m.View(), "2 → 1") {
		t.Fatal(m.View())
	}
	self := cloud.Candidate{Name: m.account, Code: "009988"}
	m.Update(waitList{hosts: []cloud.Candidate{self}})
	if s := m.View(); !strings.Contains(s, "本机测试") || strings.Contains(s, self.Code) || strings.Contains(s, "/pair") {
		t.Fatal(s)
	}
	// A newly arrived device must not take the place of the selected host.
	m.Update(waitList{hosts: []cloud.Candidate{{Name: "pc-87654321", Code: "999998"}, self}})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen.action != "join" || m.chosen.name != self.Name || m.chosen.code != self.Code {
		t.Fatal("wrong host selected")
	}
	m.Update(waitList{hosts: []cloud.Candidate{{Name: "pc-87654321", Code: "999998"}}})
	if m.choices[m.index].action != "refresh" {
		t.Fatal("switched to another device")
	}
}

func TestDeviceModesAndRefresh(t *testing.T) {
	m := &devicePage{Language: English, width: 33, height: 17}
	m.rebuild()
	if m.Init() != nil || m.choices[0].action != "login" || m.choices[1].action != "manual" {
		t.Fatal(m.View())
	}
	m.account = "pc-12345678"
	m.saved = []config.Device{{Name: "saved"}}
	m.rebuild()
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(waitList{hosts: []cloud.Candidate{{Name: "pc-87654321", Code: "001234"}}})
	if m.choices[m.index].action != "code" {
		t.Fatal("selection moved")
	}
	for _, line := range strings.Split(m.View(), "\n") {
		if ansi.StringWidth(line) >= m.width {
			t.Fatal(line)
		}
	}
	m.Update(waitList{err: errors.New("设备登录已失效 / Sign in again")})
	if !strings.Contains(m.View(), "press 5") {
		t.Fatal(m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
	if m.chosen.action != "open" || m.chosen.name != "saved" {
		t.Fatal("cannot use saved device offline")
	}
}

func TestPairingWaitScreen(t *testing.T) {
	now := time.Now()
	m := &waitPage{Language: Chinese, host: true, width: 80, deadline: now.Add(121 * time.Second), owner: "pc-12345678", value: "001122"}
	m.Update(secondTick(now))
	if s := m.View(); !strings.Contains(s, "02:01") || !strings.Contains(s, "001122") || !strings.Contains(s, "本机测试") {
		t.Fatal(s)
	}
	m.host = false
	if s := m.View(); !strings.Contains(s, "按 2") || strings.Contains(s, "连接码") {
		t.Fatal(s)
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.cancelled || cmd == nil {
		t.Fatal("Esc did not cancel pairing")
	}
	if strings.Contains(Chinese.pairProblem(context.DeadlineExceeded.Error()), "deadline") {
		t.Fatal("untranslated timeout")
	}
}
