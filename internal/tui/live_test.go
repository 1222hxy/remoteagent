package tui

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"remoteagent/internal/host"
	"remoteagent/internal/version"
)

func TestLocalAdminNotice(t *testing.T) {
	now := time.Now()
	rows := []host.Activity{{Seq: 1, Started: now, Ended: now, Tool: "request_admin_pwsh", Detail: "Get-Date\nGet-Location"}}
	m := newLivePanel(Chinese, "pc", "https://example.org", func() []host.Activity { return rows }, func() (string, bool) { return "Online", true })
	view := ansi.Strip(m.View())
	for _, part := range []string{"未执行", "UAC", "按 A", "Get-Date", "Get-Location", "0 完成"} {
		if !strings.Contains(view, part) {
			t.Fatalf("missing %q: %s", part, view)
		}
	}
	key := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")}
	check := func(want bool) {
		t.Helper()
		// Inspect scheduling only. Do not open a real elevated console.
		if _, cmd := m.Update(key); (cmd != nil) != want {
			t.Fatal("unexpected UAC action")
		}
	}
	key.Paste = true
	check(false)
	key.Paste = false
	m.hide = true
	check(false)
	if strings.Contains(m.View(), "Get-Date") {
		t.Fatal("hidden preview leaked")
	}
	m.hide = false
	m.online = false
	check(false)
	m.online = true
	m.now = now.Add(3 * time.Minute)
	check(false)
	m.now = now
	check(true)
	check(false)
	decision := adminDecision{1, rows[0].Detail, true}
	if _, cmd := m.Update(decision); cmd == nil {
		t.Fatal("local approval should schedule launch")
	}
	if _, cmd := m.Update(decision); cmd != nil {
		t.Fatal("duplicate approval")
	}
	m.Update(adminOpened{message: "已取消 UAC"})
	check(false)
	if !strings.Contains(m.View(), "已取消 UAC") {
		t.Fatal(m.View())
	}
}

func TestLiveDashboard(t *testing.T) {
	now := time.Now()
	rows := make([]host.Activity, 5)
	for i := range rows {
		rows[i] = host.Activity{Seq: uint64(5 - i), Tool: "list_software", Detail: "Visual Studio Code", Started: now.Add(-time.Second), Ended: now,
			RequestID: fmt.Sprintf("req-%d", i), Input: fmt.Sprintf("request-%d", i), Result: "result-preview", ResultBytes: 234}
	}
	m := newLivePanel(English, "pc-demo", "https://example.org", func() []host.Activity { return rows }, func() (string, bool) { return "Online", true })
	m.width = 116
	m.latency = func() time.Duration { return 37 * time.Millisecond }
	m.Update(usageSample{cpu: 23, mem: 64})
	view := func() string { return ansi.Strip(m.View()) }
	check := func(parts ...string) {
		t.Helper()
		s := view()
		for _, part := range parts {
			if !strings.Contains(s, part) {
				t.Fatalf("missing %s in %s", part, s)
			}
		}
	}
	press := func(k tea.KeyType) { m.Update(tea.KeyMsg{Type: k}) }
	check("v"+version.Current, "37ms", "23%", "64%", "Software x5", "Visual Studio Code", "req-0", "5 done")
	if runtime.GOARCH == "amd64" {
		check("x64")
	}
	press(tea.KeyEnter)
	press(tea.KeyDown)
	check("req-1")
	press(tea.KeyTab)
	check("request-1")
	press(tea.KeyTab)
	check("result-preview", "234 B")
	press(tea.KeyTab)
	check("started")
	press(tea.KeyTab)
	check("No errors")
	press(tea.KeyTab)
	press(tea.KeyEnter)
	check("Software x5")
	rows = append([]host.Activity{{Seq: 6, Tool: "run_command", Started: now, Detail: "go test ./..."}}, rows...)
	press(tea.KeyEnd)
	m.Update(liveTick(now.Add(3 * time.Second)))
	check("Cooking...", "3s")
	m.Update(liveTick(now.Add(6 * time.Second)))
	check("Working...", "6s")
	rows[0].Ended = now.Add(6 * time.Second)
	rows[0].Failure = "failed"
	rows[0].ErrorDetail = "request rejected"
	m.Update(liveTick(now.Add(7 * time.Second)))
	press(tea.KeyLeft)
	check("request rejected")
	if strings.Contains(view(), "Working...") {
		t.Fatal("spinner still running")
	}
}

func TestLiveView(t *testing.T) {
	now := time.Date(2026, 1, 2, 14, 32, 15, 0, time.UTC)
	exit := 7
	rows := []host.Activity{
		{Seq: 3, Tool: "get_system", Started: now, Ended: now.Add(34 * time.Millisecond)},
		{Seq: 2, Tool: "run_command", TaskID: "7f4621aa", Detail: "go test ./...", Started: now.Add(-time.Second * 3), Output: "ok  example/app\n\x1b[2Jrunning tests...\nAPI_TOKEN=topsecret\n"},
		{Seq: 1, Tool: "run_command", TaskID: "01234567", Detail: "echo hello", Started: now.Add(-time.Minute), Ended: now.Add(-time.Minute + time.Second), Failure: "exited", ExitCode: &exit},
	}
	m := newLivePanel(Chinese, "pc-demo", "https://example.org", func() []host.Activity { return rows }, func() (string, bool) { return "已连接", true })
	m.now = now
	m.start = now.Add(-time.Minute * 3)
	s := ansi.Strip(m.View())
	t.Log("\n" + s)
	for _, part := range []string{"系统概览", "1 运行中", "1 完成", "1 失败", "go test ./...", "running tests...", "[redacted]"} {
		if !strings.Contains(s, part) {
			t.Fatal(part, s)
		}
	}
	if strings.Contains(s, "topsecret") || strings.Contains(s, "\x1b") {
		t.Fatal(s)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if !strings.Contains(m.View(), "退出码 7") {
		t.Fatal(m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("h")})
	if strings.Contains(m.View(), "hello") {
		t.Fatal("hidden command leaked")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if m.focus != 0 {
		t.Fatal("did not resume following")
	}
	m.hide = false
	rows[1].Detail = strings.Repeat("长命令 ", 500)
	for _, size := range [][2]int{{2, 1}, {32, 8}, {38, 12}, {60, 15}, {110, 36}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(m.View(), "\n")
		if len(lines) > size[1] {
			t.Fatalf("too tall %v", size)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) >= size[0] {
				t.Fatalf("too wide %v %s", size, line)
			}
		}
	}
}
func TestConnectionChangesWithoutInput(t *testing.T) {
	state := "Connecting"
	m := newLivePanel(English, "pc", "https://example.org", func() []host.Activity { return nil }, func() (string, bool) { return state, state == "Online" })
	now := m.now
	for _, s := range []struct {
		seconds      int
		state, timer string
	}{
		{0, "Connecting", ""}, {1, "Online", "00:00:00"}, {6, "Online", "00:00:05"},
		{7, "Reconnecting", ""}, {8, "Online", "00:00:00"},
	} {
		state = s.state
		_, cmd := m.Update(liveTick(now.Add(time.Duration(s.seconds) * time.Second)))
		view := ansi.Strip(m.View())
		if cmd == nil || !strings.Contains(view, s.state) || strings.Contains(view, "refresh") || (s.timer == "" && strings.Contains(view, "00:00:")) || !strings.Contains(view, s.timer) {
			t.Fatal(view)
		}
	}
}

func TestLiveEnglishAndStop(t *testing.T) {
	m := newLivePanel(English, "pc-demo", "https://example.org", func() []host.Activity { return nil }, func() (string, bool) { return "Online", true })
	if !ascii(ansi.Strip(m.View())) || !strings.Contains(m.View(), "Waiting for a tool call") {
		t.Fatal(m.View())
	}
	stop := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")}
	if _, cmd := m.Update(stop); cmd != nil || !m.confirm {
		t.Fatal("must not stop on first press")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.confirm {
		t.Fatal("did not cancel")
	}
	m.Update(stop)
	if _, cmd := m.Update(stop); cmd == nil {
		t.Fatal("could not stop")
	}
}

func TestLiveResponsiveFrames(t *testing.T) {
	now := time.Now()
	rows := make([]host.Activity, 20)
	for i := range rows {
		rows[i] = host.Activity{Seq: uint64(20 - i), Tool: "run_command", Detail: strings.Repeat("task ", 45), Started: now, Output: strings.Repeat("result\n", 35)}
	}
	m := newLivePanel(Chinese, "pc-demo", "https://example.org", func() []host.Activity { return rows }, func() (string, bool) { return "已连接", true })
	m.tab = tabLogs
	for _, size := range [][2]int{{38, 12}, {52, 20}, {53, 19}, {74, 21}, {80, 24}, {104, 31}, {140, 35}, {198, 45}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		s := ansi.Strip(m.View())
		lines := strings.Split(s, "\n")
		if len(lines) != size[1]-1 || !strings.Contains(lines[len(lines)-1], "停止") {
			t.Fatalf("hidden footer at %v\n%s", size, s)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) >= size[0] {
				t.Fatalf("wrapped line at %v: %q", size, line)
			}
		}
		if size[0] >= 53 && (strings.Count(s, "╭") != 2 || strings.Count(s, "╯") != 2 || !strings.Contains(s, "命令输出")) {
			t.Fatalf("missing frame at %v\n%s", size, s)
		}
		if size[0] > 148 && ansi.StringWidth(lines[0]) < size[0]-6 {
			t.Fatal("width still capped")
		}
		if size[0] == 80 && !strings.Contains(s, "ChatGPT MCP") {
			t.Fatal(s)
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	if m.scroll == 0 {
		t.Fatal("log paging disabled")
	}
}

func TestLiveResizeAndURL(t *testing.T) {
	const base = "https://ra.cocoseek.xyz"
	for _, lang := range []Language{Chinese, English} {
		m := newLivePanel(lang, "pc-00000001", base+"/", func() []host.Activity { return nil }, func() (string, bool) { return "Online", true })
		view := func() string { return ansi.Strip(m.View()) }
		key := func(s string) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}) }
		for _, size := range [][2]int{{80, 24}, {140, 48}, {53, 19}, {36, 12}, {80, 36}, {200, 60}} {
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			s := view()
			lines := strings.Split(s, "\n")
			if strings.Count(s, base+"/mcp") != 1 || len(lines) != size[1]-1 || !strings.Contains(lines[len(lines)-1], "U ") {
				t.Fatalf("idle panel at %v\n%s", size, s)
			}
			if size[0] >= 53 && !strings.Contains(lines[len(lines)-2], lang.Text("╯", "+")) {
				t.Fatalf("detail frame did not extend to footer at %v\n%s", size, s)
			}
			if size[0] >= 140 && !strings.Contains(lines[2], base) {
				t.Fatal("URL should fit beside device name", s)
			}
			if size[0] == 53 && !strings.Contains(lines[2], base) {
				t.Fatal("expected URL on its own line", s)
			}
		}
		for _, k := range []string{"u", "H", "u", "h"} {
			key(k)
			if strings.Contains(view(), base) {
				t.Fatal("address unexpectedly visible after", k)
			}
		}
		key("U")
		if !strings.Contains(view(), base+"/mcp") {
			t.Fatal(view())
		}
	}
}

func TestLiveLongURLAndWarning(t *testing.T) {
	base := "https://" + strings.Repeat("long-subdomain.", 10) + "example.org"
	m := newLivePanel(English, "pc", base, func() []host.Activity { return nil }, func() (string, bool) { return strings.Repeat("offline ", 20), false })
	for _, size := range [][2]int{{28, 12}, {51, 18}, {53, 19}, {68, 22}, {80, 30}, {110, 32}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(ansi.Strip(m.View()), "\n")
		if len(lines) != size[1]-1 || !strings.Contains(lines[len(lines)-1], "stop") {
			t.Fatalf("footer displaced at %v: %q", size, lines)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) >= size[0] {
				t.Fatalf("overflow at %v: %q", size, line)
			}
		}
		if size[0] >= 53 && !strings.Contains(strings.NewReplacer("|", "", " ", "").Replace(strings.Join(lines, "")), base+"/mcp") {
			t.Fatalf("URL lost at %v: %q", size, lines)
		}
	}
}

func TestLiveCopyAndHighlight(t *testing.T) {
	a := host.Activity{Seq: 1, Tool: "get_system", Started: time.Now(), Input: `{"arg":"hello \"there\"","count":42,"ok":true}`, Result: `{"result":"成功"}`, Output: "API_TOKEN=topsecret\n"}
	m := newLivePanel(Chinese, "pc", "https://example.org", func() []host.Activity { return []host.Activity{a} }, func() (string, bool) { return "Online", true })
	m.width = 33
	m.tab = tabInput
	if s := m.copyText(a); s != a.Input || ansi.Strip(highlightJSON(s)) != a.Input {
		t.Fatal(s)
	}
	m.height = 12
	m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.scroll != 1 {
		t.Fatal("skipped content in single-line detail pane")
	}
	m.tab = tabOutput
	if s := m.copyText(a); s != a.Result {
		t.Fatal(s)
	}
	m.tab = tabLogs
	if s := m.copyText(a); strings.Contains(s, "topsecret") || !strings.Contains(s, "[redacted]") {
		t.Fatal(s)
	}
	key := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")}
	if _, cmd := m.Update(key); cmd == nil {
		t.Fatal("missing clipboard command")
	}
	m.Update(copyResult{})
	if !strings.Contains(m.View(), "已复制") {
		t.Fatal(m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("h")})
	if _, cmd := m.Update(key); cmd != nil || m.copyText(a) != "" || strings.Contains(m.View(), "example.org") {
		t.Fatal("hidden details exposed")
	}
}

func TestLocalAdminReviewBoundToOneLiveRequest(t *testing.T) {
	for _, change := range []string{"decline", "expired", "changed", "removed", "hidden", "offline", "selection", "valid"} {
		t.Run(change, func(t *testing.T) {
			now := time.Now()
			rows := []host.Activity{{Seq: 1, Ended: now, Tool: "request_admin_pwsh", Detail: "Get-Date"}, {Seq: 2, Ended: now, Tool: "request_admin_pwsh", Detail: "Get-Location"}}
			online := true
			m := newLivePanel(English, "pc", "https://example.org", func() []host.Activity { return rows }, func() (string, bool) { return "", online })
			first := rows[0]
			m.reviewAdmin(first)
			switch change {
			case "expired":
				m.now = now.Add(2 * time.Minute)
			case "changed":
				rows[0].Detail = "Get-Location"
			case "removed":
				rows = rows[1:]
			case "hidden":
				m.hide = true
			case "offline":
				online = false
			case "selection":
				m.focus = 2
			}
			d := adminDecision{1, first.Detail, change != "decline"}
			if got := m.afterReview(d) != nil; got != (change == "valid") {
				t.Fatal("unexpected launch decision", got)
			}
			if m.afterReview(d) != nil {
				t.Fatal("replay")
			}
			m.finishAdmin("done")
			m.hide = false
			m.now = now
			online = true
			m.reviewAdmin(host.Activity{Seq: 2, Ended: now, Tool: "request_admin_pwsh", Detail: "Get-Location"})
			m.finishAdmin("done")
			if m.canOpenAdmin(first) {
				t.Fatal("allowed old approval after switching requests")
			}
		})
	}
}
