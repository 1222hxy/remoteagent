package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestUpdateCenter(t *testing.T) {
	t.Setenv("RA_AUTO_UPDATE", "")
	dir := t.TempDir()
	calls := make(chan bool, 4)
	fetch := func(ctx context.Context, install bool, progress func(int64, int64)) (map[string]any, error) {
		calls <- install
		if install {
			progress(512, 1024)
		}
		return map[string]any{"latest": "v9.0.0", "available": true, "installed": install,
			"changelog": "## 新功能\n[说明](https://example.org)", "changelog_en": "## What's new"}, nil
	}
	u := startUpdates(t.Context(), dir, fetch)
	defer u.close()
	wait := func(u *updateCenter, install bool) {
		t.Helper()
		select {
		case got := <-calls:
			if got != install {
				t.Fatal("install", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no check")
		}
		for deadline := time.Now().Add(time.Second); u.state().checking && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
	}
	wait(u, false)
	s := u.state()
	if !strings.Contains(s.summary(Chinese), "v9.0.0") || !strings.Contains(s.details(Chinese), "新功能") ||
		strings.Contains(s.details(Chinese), "https:") || !strings.Contains(s.details(English), "What's new") {
		t.Fatal(s.details(Chinese))
	}
	if err := u.toggle(); err != nil {
		t.Fatal(err)
	}
	wait(u, true)
	if !u.state().installed || !strings.Contains(u.state().summary(English), "Reopen") {
		t.Fatal(u.state())
	}
	next := startUpdates(t.Context(), dir, fetch)
	defer next.close()
	wait(next, true)
	t.Setenv("RA_AUTO_UPDATE", "0")
	off := startUpdates(t.Context(), dir, fetch)
	defer off.close()
	wait(off, false)
	if !off.state().forced || off.state().auto {
		t.Fatal(off.state())
	}
}

func TestQueuedUpdatePreference(t *testing.T) {
	for _, tc := range []struct {
		name   string
		manual bool
	}{{"automatic", false}, {"manual", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RA_AUTO_UPDATE", "")
			calls := make(chan bool, 1)
			resume := make(chan struct{})
			u := startUpdates(t.Context(), t.TempDir(), func(ctx context.Context, install bool, _ func(int64, int64)) (map[string]any, error) {
				calls <- install
				select {
				case <-ctx.Done():
				case <-resume:
				}
				return nil, nil
			})
			defer u.close()
			if <-calls {
				t.Fatal("unexpected initial installation")
			}
			if err := u.toggle(); err != nil {
				t.Fatal(err)
			}
			if tc.manual {
				u.check(manualInstall)
			}
			if err := u.toggle(); err != nil {
				t.Fatal(err)
			}
			close(resume)
			select {
			case install := <-calls:
				if install != tc.manual || u.state().auto {
					t.Fatal(install, u.state())
				}
			case <-time.After(2 * time.Second):
				t.Fatal("pending update lost")
			}
		})
	}
}

func TestDisableDuringAutoDownload(t *testing.T) {
	t.Setenv("RA_AUTO_UPDATE", "")
	checked := make(chan struct{})
	started := make(chan struct{})
	u := startUpdates(t.Context(), t.TempDir(), func(ctx context.Context, install bool, _ func(int64, int64)) (map[string]any, error) {
		if install {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		close(checked)
		return nil, nil
	})
	defer u.close()
	<-checked
	if err := u.toggle(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("download never started")
	}
	if err := u.toggle(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Second); u.state().checking && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if s := u.state(); s.checking || s.auto || s.err != nil || s.installed {
		t.Fatal(s)
	}
}

func TestUpdatePages(t *testing.T) {
	m := picker{title: "Updates", width: 70, height: 20, labels: []string{"Install", "Back"}, pages: true,
		note: "Changelog\n" + strings.Repeat("item\n", 30) + "last"}
	first := ansi.Strip(m.View())
	if !strings.Contains(first, "Changelog") || !strings.Contains(first, "PgUp/Dn") || strings.Count(first, "\n") >= m.height {
		t.Fatal(first)
	}
	for range 10 {
		m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	if !strings.Contains(m.View(), "last") {
		t.Fatal(m.View())
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !strings.Contains(m.View(), "Changelog") {
		t.Fatal(m.View())
	}
	if s := (updateState{checking: true, done: 5, total: 10}).summary(English); !strings.Contains(s, "50%") {
		t.Fatal(s)
	}
}
