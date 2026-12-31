package session

import (
	"context"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
)

func TestBackgroundJobs(t *testing.T) {
	limits := Defaults()
	limits.MaxJobs = 1
	m := New(limits)
	defer m.Close()
	request, cancel := context.WithCancel(t.Context())
	started, release := make(chan struct{}), make(chan struct{})
	work := func(ctx context.Context, progress func(int64, int64)) p.Response {
		progress(4, 10)
		close(started)
		select {
		case <-ctx.Done():
			return p.Fail(p.Cancelled, "cancelled")
		case <-release:
			return p.OK("result")
		}
	}
	launch := m.Submit(request, "owner", "scan", time.Minute, work)
	<-started
	cancel()
	if r := m.Submit(t.Context(), "owner", "duplicate", time.Second, work); r.Error == nil || r.Error.Code != p.Busy {
		t.Fatal("limits")
	}
	q := p.Request{Op: "status", ID: launch.TaskID}
	if r := m.Do(t.Context(), "other", q); r.Error == nil || r.Error.Code != p.Missing {
		t.Fatal("wrong owner")
	}
	if r := m.Do(t.Context(), "owner", q); r.State != "running" || r.Progress.Completed != 4 {
		t.Fatal("progress")
	}
	close(release)
	if s, ok := m.Await(t.Context(), "owner", q.ID); !ok || s.State != "exited" {
		t.Fatal(s)
	}
	q.Op = "read"
	if r := m.Do(t.Context(), "owner", q); string(r.Data) != "\"result\"" {
		t.Fatal("result")
	}
	m.Reap(time.Now().Add(time.Hour))
	if m.Has(q.ID) {
		t.Fatal("expired job retained")
	}
	for _, kill := range []bool{false, true} {
		timeout := 10 * time.Millisecond
		if kill {
			timeout = time.Minute
		}
		r := m.Submit(t.Context(), "owner", "scan", timeout, func(ctx context.Context, _ func(int64, int64)) p.Response { <-ctx.Done(); return p.OK(nil) })
		if kill {
			m.Do(t.Context(), "owner", p.Request{Op: "kill", ID: r.TaskID})
		}
		s, ok := m.Await(t.Context(), "owner", r.TaskID)
		if !ok || s.ToolError == nil || kill && s.ToolError.Code != p.Cancelled || !kill && s.ToolError.Code != p.Timeout {
			t.Fatal(s)
		}
	}
}
