package session

import (
	"context"
	"reflect"
	"time"

	p "remoteagent/internal/protocol"
)

// WaitTasks waits on the jobs' completion channels, never on their output.
// Keep the references for this call even if retention expires while waiting.
func (m *Manager) WaitTasks(ctx context.Context, owner string, ids []string, all bool, waitMS int) ([]p.Status, *p.Fault) {
	if len(ids) == 0 || len(ids) > 32 || waitMS < 0 || waitMS > 5000 {
		return nil, p.Fail(p.Invalid, "需要 1 到 32 个任务，等待范围 0 到 5000 毫秒").Error
	}
	jobs := make([]*job, 0, len(ids))
	seen := map[string]bool{}
	m.mu.RLock()
	for _, id := range ids {
		if !p.ValidID(id) || seen[id] {
			m.mu.RUnlock()
			return nil, p.Fail(p.Invalid, "任务编号无效或重复").Error
		}
		seen[id] = true
		j := m.jobs[id]
		if j == nil || j.owner != owner || j.st.TaskID == "" {
			m.mu.RUnlock()
			return nil, p.Fail(p.Missing, "任务 %s 不存在或已过期", id).Error
		}
		jobs = append(jobs, j)
	}
	m.mu.RUnlock()
	if waitMS > 0 {
		deadline, cancel := context.WithTimeout(ctx, time.Duration(waitMS)*time.Millisecond)
		defer cancel()
		cases := make([]reflect.SelectCase, len(jobs)+1)
		cases[0] = reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(deadline.Done())}
		for i, j := range jobs {
			cases[i+1] = reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(j.done)}
		}
		for len(cases) > 1 {
			i, _, _ := reflect.Select(cases)
			if i == 0 || !all {
				break
			}
			cases[i] = cases[len(cases)-1]
			cases = cases[:len(cases)-1]
		}
	}
	if ctx.Err() != nil {
		return nil, p.Fail(p.Cancelled, "等待已取消").Error
	}
	statuses := make([]p.Status, len(jobs))
	for i, j := range jobs {
		j.mu.Lock()
		statuses[i] = j.snapshot()
		j.mu.Unlock()
	}
	return statuses, nil
}

// LogWindow copies the retained merged log in chronological order in one
// snapshot. Formatting and regular expressions run after releasing the lock.
func (m *Manager) LogWindow(ctx context.Context, owner string, q p.Request) (p.Response, []byte) {
	return m.LogSuffix(ctx, owner, q, 0)
}

// LogSuffix optionally bounds the copy to the newest maxBytes. Gap still
// describes retention loss, independent of the caller's snapshot size.
func (m *Manager) LogSuffix(ctx context.Context, owner string, q p.Request, maxBytes int64) (p.Response, []byte) {
	if q.Offset < 0 || q.WaitMS < 0 || q.WaitMS > 5000 {
		return p.Fail(p.Invalid, "无效的读取位置或等待时长"), nil
	}
	m.mu.RLock()
	j := m.jobs[q.ID]
	m.mu.RUnlock()
	if j == nil || j.owner != owner {
		return p.Fail(p.Missing, "任务不存在或已过期"), nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancel != nil {
		return p.Fail(p.Invalid, "结构化任务请使用 raw 模式"), nil
	}
	if q.Offset > j.log.end {
		return p.Fail(p.Invalid, "读取位置超出输出范围"), nil
	}
	j.waitOutput(ctx, q)
	r := j.response()
	first := max(q.Offset, r.FirstOffset)
	r.Gap = first > q.Offset
	if maxBytes > 0 {
		first = max(first, r.EndOffset-maxBytes)
	}
	data := make([]byte, r.EndOffset-first)
	if len(data) > 0 {
		start := int(first % int64(j.log.capacity))
		n := copy(data, j.log.buf[start:])
		copy(data[n:], j.log.buf[:len(data)-n])
	}
	return r, data
}
