package session

import (
	"context"
	"errors"
	"time"

	p "remoteagent/internal/protocol"
)

// Work runs on the host independently of the request that submitted it.
// Results are immutable after publication and charged to the same retention
// budget as process output. Progress updates replace the previous snapshot.
type Work func(context.Context, func(completed, total int64)) p.Response

func (m *Manager) Submit(request context.Context, owner, tool string, timeout time.Duration, work Work) p.Response {
	if timeout <= 0 || work == nil {
		return p.Fail(p.Invalid, "任务或时限无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	now := time.Now()
	j := &job{owner: owner, done: make(chan struct{}), lastAccess: now, cancel: cancel}
	j.st = p.Status{Tool: tool, TaskID: p.NewID(), State: "running", Started: now.UTC().Format(time.RFC3339Nano)}
	start := j.response()
	if r := m.reserve(request, j); r.Error != nil {
		cancel()
		return r
	}
	go func() {
		defer cancel()
		result := work(ctx, func(n, total int64) {
			j.mu.Lock()
			j.st.Progress = &p.Progress{Completed: n, Total: max(0, total)}
			j.mu.Unlock()
		})
		state, code := "exited", 0
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			state, code = "timeout", -1
		case ctx.Err() != nil:
			state, code = "terminated", -1
		case result.Error != nil:
			state, code = "failed", -1
		}
		m.finish(j, state, code, nil, &result)
	}()
	return start
}

// Await is for local completion observers. It does not renew retention.
func (m *Manager) Await(ctx context.Context, owner, id string) (p.Status, bool) {
	m.mu.RLock()
	j := m.jobs[id]
	m.mu.RUnlock()
	if j == nil || j.owner != owner {
		return p.Status{}, false
	}
	select {
	case <-j.done:
		j.mu.Lock()
		defer j.mu.Unlock()
		return j.snapshot(), true
	case <-ctx.Done():
		return p.Status{}, false
	}
}
