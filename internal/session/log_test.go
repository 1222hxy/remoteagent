package session

import (
	"strings"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/terminal"
)

func TestResumeAfterWrap(t *testing.T) {
	h := history{capacity: 6}
	h.append([]byte("abcdefg"), 'o')
	h.append([]byte("hi"), 'e')
	s := p.Status{}
	h.read(&s, 1)
	var out, diag string
	for _, c := range s.Chunks {
		if c.Stream == "stdout" {
			out += string(c.Data)
		} else if c.Stream == "stderr" {
			diag += string(c.Data)
		}
	}
	if !s.Gap || s.NextOffset != 9 || out != "defg" || diag != "hi" {
		t.Fatalf("unexpected replay: %+v", s)
	}
	h.append([]byte("j"), 'o')
	replay := p.Status{}
	h.read(&replay, s.NextOffset)
	if replay.Gap || len(replay.Chunks) != 1 || string(replay.Chunks[0].Data) != "j" {
		t.Fatal("cursor repeated or lost output")
	}
}

func TestConcurrentLimitAndRetention(t *testing.T) {
	limits := Defaults()
	limits.MaxJobs = 1
	m := New(limits)
	defer m.Close()
	call := func(q p.Request) p.Response { return m.Do(t.Context(), "owner", q) }

	// A non-interactive shell with no commands exits only after receiving EOF.
	first := call(p.Request{Op: "start", Args: terminal.DefaultShell(), CloseStdin: true})
	if first.Status == nil || first.State != "running" {
		t.Fatalf("start failed: %+v", first)
	}
	m.mu.RLock()
	done := m.jobs[first.ID()].done
	m.mu.RUnlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("closed stdin did not deliver EOF")
	}
	query := p.Request{Op: "status", ID: first.ID()}
	if r := call(query); r.Status == nil || r.State != "exited" || r.ExitCode == nil || m.HasActiveTask("owner") {
		t.Fatal("the completed result was not retained")
	}
	// Exercise fast failed starts without spawning hundreds of children.
	for range maxResults {
		r := call(p.Request{Op: "start", Args: []string{""}})
		if r.Status == nil || r.State != "start_failed" {
			t.Fatal("a finished job occupied the only execution slot")
		}
	}
	if r := call(query); !m.Has(first.ID()) || r.Error == nil || !strings.Contains(r.Error.Message, "淘汰") {
		t.Fatal("expected an eviction notice and a retained receipt")
	}
	if r := m.Do(t.Context(), "other", query); r.Error == nil || strings.Contains(r.Error.Message, "淘汰") {
		t.Fatal("eviction disclosed to a different owner")
	}
	live := call(p.Request{Op: "start", Args: terminal.DefaultShell()})
	if !m.HasActiveTask("owner") || m.HasActiveTask("other") {
		t.Fatal("live task indicator was not scoped to its owner")
	}
	if r := call(p.Request{Op: "start", Args: []string{""}}); r.Error == nil || r.Error.Code != p.Busy {
		t.Fatal("concurrent limit was not enforced")
	}
	m.Reap(time.Now().Add(limits.Retain))
	if m.Has(first.ID()) || live.Status == nil || !m.Has(live.ID()) {
		t.Fatal("retention cleanup lost the live job or kept stale metadata")
	}
}
