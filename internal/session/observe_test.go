package session

import (
	"context"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
)

func TestWaitTasks(t *testing.T) {
	m := New(Defaults())
	defer m.Close()
	first, second := make(chan struct{}), make(chan struct{})
	launch := func(done chan struct{}) string {
		return m.Submit(t.Context(), "me", "test", time.Minute, func(ctx context.Context, _ func(int64, int64)) p.Response {
			select {
			case <-done:
				return p.OK(true)
			case <-ctx.Done():
				return p.Fail(p.Cancelled, "stopped")
			}
		}).TaskID
	}
	ids := []string{launch(first), launch(second)}
	if _, err := m.WaitTasks(t.Context(), "other", ids, false, 1); err == nil || err.Code != p.Missing {
		t.Fatal("owner check", err)
	}
	if _, err := m.WaitTasks(t.Context(), "me", []string{ids[0], ids[0]}, false, 0); err == nil || err.Code != p.Invalid {
		t.Fatal("duplicate", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.WaitTasks(cancelled, "me", ids, true, 5000); err == nil || err.Code != p.Cancelled {
		t.Fatal("cancel", err)
	}
	close(second)
	states, err := m.WaitTasks(t.Context(), "me", ids, false, 1000)
	if err != nil || states[0].Done() || !states[1].Done() || states[1].TaskID != ids[1] {
		t.Fatal(states, err)
	}
	states, err = m.WaitTasks(t.Context(), "me", ids, true, 5)
	if err != nil || states[0].Done() || !states[1].Done() {
		t.Fatal(states, err)
	}
	close(first)
	states, err = m.WaitTasks(t.Context(), "me", ids, true, 1000)
	if err != nil || !states[0].Done() || !states[1].Done() {
		t.Fatal(states, err)
	}
}

func TestLogWindowWrap(t *testing.T) {
	m := New(Defaults())
	id := p.NewID()
	j := &job{owner: "me", log: history{capacity: 6}, st: p.Status{TaskID: id, State: "running"}}
	m.jobs[id] = j
	j.log.append([]byte("abcdefg"), 'o')
	j.log.append([]byte("hi"), 'e')
	r, b := m.LogWindow(t.Context(), "me", p.Request{ID: id})
	if r.Error != nil || !r.Gap || r.NextOffset != 9 || string(b) != "defghi" {
		t.Fatal(r, string(b))
	}
	_, part := m.LogWindow(t.Context(), "me", p.Request{ID: id, Offset: 5})
	s, suffix := m.LogSuffix(t.Context(), "me", p.Request{ID: id, Offset: 3}, 4)
	if s.Gap || s.FirstOffset != 3 || s.NextOffset != 9 || string(suffix) != "fghi" {
		t.Fatal(s, string(suffix))
	}
	j.log.append([]byte("overwritten"), 'o')
	if string(part) != "fghi" || string(b) != "defghi" {
		t.Fatal("window shared mutable history")
	}
	if other, _ := m.LogWindow(t.Context(), "other", p.Request{ID: id}); other.Error == nil || other.Error.Code != p.Missing {
		t.Fatal(other)
	}
}
