// Package session owns processes and their output on the host. Its lifetime
// is independent of individual HTTP requests and network connections.
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/terminal"
)

type Limits struct {
	Buffer       int
	Retain, Idle time.Duration
	MaxJobs      int
}

func Defaults() Limits { return Limits{4 << 20, 30 * time.Minute, 30 * time.Minute, 32} }

const (
	maxResults     = 256
	maxResultBytes = 64 << 20
	maxCompletions = 1 << 14 // Matches the host's request receipt limit.
)

type completion struct {
	id    string
	at    time.Time
	bytes int
}

type Manager struct {
	mu          sync.RWMutex
	jobs        map[string]*job
	limits      Limits
	closed      bool
	active      int
	completed   []completion      // Oldest first. Only the evicted prefix lacks results.
	evicted     map[string]string // ID to owner, retained for request deduplication.
	resultBytes int
}

func New(l Limits) *Manager {
	return &Manager{jobs: make(map[string]*job), limits: l, evicted: make(map[string]string)}
}

// Has also protects a start receipt when capacity pressure removed the output
// before its retention period elapsed.
func (m *Manager) Has(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, known := m.evicted[id]
	return known || m.jobs[id] != nil
}

// HasActiveTask excludes persistent shells and retained results. The owner,
// task ID and done channel are fixed before the job becomes visible.
func (m *Manager) HasActiveTask(owner string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.active == 0 {
		return false
	}
	for _, j := range m.jobs {
		if j.owner != owner || j.st.TaskID == "" {
			continue
		}
		select {
		case <-j.done:
		default:
			return true
		}
	}
	return false
}

type job struct {
	owner      string
	mu         sync.Mutex
	stdin      sync.Mutex
	proc       *terminal.Process
	cancel     context.CancelFunc
	result     json.RawMessage
	event      chan struct{}
	done       chan struct{}
	st         p.Status
	log        history
	lastAccess time.Time
	finished   time.Time
	stopping   string
	// A user can explicitly mark a persistent prompt as idle on detach.
	idle bool
}

type output struct {
	j      *job
	stream byte
}

func (w output) Write(b []byte) (int, error) {
	j := w.j
	j.mu.Lock()
	if !j.st.Done() {
		j.log.append(b, w.stream)
		j.notify()
	}
	j.mu.Unlock()
	return len(b), nil
}
func (j *job) notify() {
	if j.event != nil {
		close(j.event)
		j.event = nil
	}
}
func (j *job) snapshot() p.Status {
	s := j.st
	s.FirstOffset = j.log.first()
	s.EndOffset = j.log.end
	s.NextOffset = j.log.end
	return s
}
func (j *job) response() p.Response {
	s := j.snapshot()
	return p.Response{Version: 1, Status: &s}
}
func (m *Manager) finish(j *job, state string, code int, err error, result *p.Response) p.Response {
	// Wait has closed the process descriptors. Publish the last input
	// acknowledgement before publishing the final status.
	j.stdin.Lock()
	defer j.stdin.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.stopping != "" {
		state = j.stopping
	}
	// A stop can race the last instruction of a tool. Publish either the
	// result or its terminal error together with the final state.
	if result != nil {
		switch state {
		case "terminated":
			j.st.ToolError = p.Fail(p.Cancelled, "后台任务已取消").Error
		case "timeout":
			j.st.ToolError = p.Fail(p.Timeout, "后台任务超过执行时限").Error
		case "failed":
			j.st.ToolError = result.Error
		case "exited":
			j.result = result.Data
		}
	}
	j.st.State = state
	if err != nil {
		j.st.Reason = err.Error()
	}
	if code >= 0 && state == "exited" {
		j.st.ExitCode = &code
	}
	j.proc = nil
	m.active--
	now := time.Now()
	j.finished = now
	size := cap(j.log.buf) + cap(j.log.tags) + len(j.st.Reason) + cap(j.result)
	m.completed = append(m.completed, completion{id: j.st.ID(), at: now, bytes: size})
	m.resultBytes += size
	m.trim(now)
	j.notify()
	close(j.done)
	return j.response()
}

// trim runs with m.mu held. Never evict a live process. Keep the newest
// result even when its configured output buffer alone exceeds the budget.
func (m *Manager) trim(now time.Time) {
	for len(m.completed) > 0 {
		old := m.completed[0]
		if len(m.completed) <= maxCompletions && now.Sub(old.at) < m.limits.Retain {
			break
		}
		delete(m.jobs, old.id)
		delete(m.evicted, old.id)
		m.resultBytes -= old.bytes
		m.completed = m.completed[1:]
	}
	for n := len(m.completed) - len(m.evicted); n > 1 && (n > maxResults || m.resultBytes > maxResultBytes); n-- {
		old := &m.completed[len(m.evicted)]
		m.evicted[old.id] = m.jobs[old.id].owner
		delete(m.jobs, old.id)
		m.resultBytes -= old.bytes
		old.bytes = 0
	}
}

func (j *job) stop(why string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.stopLocked(why)
}

func (j *job) stopLocked(why string) error {
	if j.st.Done() || j.stopping != "" {
		return nil
	}
	if j.cancel != nil {
		j.cancel()
	}
	if j.proc != nil {
		if err := j.proc.Kill(); err != nil {
			return err
		}
	}
	// A shutdown racing Start will be honored as soon as the handle exists.
	j.stopping = why
	return nil
}

func (m *Manager) reserve(ctx context.Context, j *job) p.Response {
	m.mu.Lock()
	if m.active >= m.limits.MaxJobs || m.closed {
		m.mu.Unlock()
		return p.Fail(p.Busy, "目标机达到并发任务上限或正在关闭")
	}
	if ctx.Err() != nil {
		m.mu.Unlock()
		return p.Fail(p.Cancelled, "启动前请求已取消")
	}
	m.jobs[j.st.ID()] = j
	m.active++
	m.mu.Unlock()

	return p.Response{}
}

func (m *Manager) start(ctx context.Context, owner string, q p.Request) p.Response {
	persistent := q.Op == "open"
	if len(q.Args) == 0 {
		if !persistent {
			return p.Fail(p.Invalid, "缺少程序名和参数")
		}
		q.Args = terminal.DefaultShell()
	}
	if q.TimeoutMS < 0 || q.TimeoutMS > math.MaxInt64/int64(time.Millisecond) {
		return p.Fail(p.Invalid, "超时参数无效")
	}
	id := p.NewID()
	now := time.Now()
	j := &job{owner: owner, done: make(chan struct{}), lastAccess: now, log: history{capacity: m.limits.Buffer, pty: q.PTY || persistent}}
	j.st = p.Status{Tool: q.Name, State: "starting", Started: now.UTC().Format(time.RFC3339Nano), PTY: j.log.pty}
	if persistent {
		j.st.SessionID = id
	} else {
		j.st.TaskID = id
	}
	if r := m.reserve(ctx, j); r.Error != nil {
		return r
	}
	// Reserve a slot first. Do not block unrelated jobs or output on an OS launch.
	proc, err := terminal.Start(terminal.Options{Args: q.Args, Dir: q.Dir, PTY: j.st.PTY, Cols: q.Cols, Rows: q.Rows}, output{j, 'o'}, output{j, 'e'})
	if err != nil {
		return m.finish(j, "start_failed", -1, err, nil)
	}
	if q.CloseStdin && !j.st.PTY {
		// Deliver EOF before publishing the process for interactive input.
		_ = proc.CloseInput()
	}
	j.mu.Lock()
	j.proc = proc
	j.st.State = "running"
	if j.stopping != "" {
		_ = proc.Kill()
	}
	resp := j.response()
	j.mu.Unlock()
	go func() {
		if q.TimeoutMS > 0 {
			timer := time.AfterFunc(time.Duration(q.TimeoutMS)*time.Millisecond, func() { _ = j.stop("timeout") })
			defer timer.Stop()
		}
		code, e := proc.Wait()
		if code < 0 {
			m.finish(j, "terminated", -1, e, nil)
			return
		}
		// The process has an exit code even if a descendant retained the
		// output pipe after it exited. Report both facts independently.
		if e != nil {
			e = fmt.Errorf("主进程已退出，输出可能不完整：%w", e)
		}
		m.finish(j, "exited", code, e, nil)
	}()
	return resp
}

func (m *Manager) list(owner string) p.Response {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []p.Status{}
	for _, j := range m.jobs {
		if j.owner == owner {
			j.mu.Lock()
			out = append(out, j.snapshot())
			j.mu.Unlock()
		}
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Started < out[k].Started })
	return p.OK(out)
}

// Preview copies a bounded tail without advancing a remote reader's cursor
// or renewing the job's idle timeout. The two streams share one byte order.
func (m *Manager) Preview(owner, id string, previous int64) (p.Status, time.Time, string, json.RawMessage, bool) {
	m.mu.RLock()
	j := m.jobs[id]
	m.mu.RUnlock()
	if j == nil || j.owner != owner {
		return p.Status{}, time.Time{}, "", nil, false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.snapshot()
	var tail string
	if s.EndOffset != previous && len(j.log.buf) > 0 {
		n := min(4096, len(j.log.buf))
		pos := int((j.log.end - int64(n)) % int64(j.log.capacity))
		b := make([]byte, n)
		k := copy(b, j.log.buf[pos:])
		copy(b[k:], j.log.buf[:n-k])
		tail = string(b)
	}
	// Background results are immutable once published.
	return s, j.finished, tail, j.result, true
}

// Called with j.mu held. Release it while waiting for new output or exit.
func (j *job) waitOutput(ctx context.Context, q p.Request) {
	if q.Offset == j.log.end && !j.st.Done() && q.WaitMS > 0 {
		if j.event == nil {
			j.event = make(chan struct{})
		}
		ch := j.event
		j.mu.Unlock()
		timer := time.NewTimer(time.Duration(q.WaitMS) * time.Millisecond)
		select {
		case <-ch:
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
		j.mu.Lock()
	}
}

func (j *job) read(ctx context.Context, q p.Request) p.Response {
	if q.Offset < 0 || q.WaitMS < 0 || q.WaitMS > 5000 {
		return p.Fail(p.Invalid, "无效的读取位置或等待时长")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if q.Offset > j.log.end {
		return p.Fail(p.Invalid, "读取位置超出输出范围")
	}
	j.waitOutput(ctx, q)
	r := j.response()
	j.log.read(r.Status, q.Offset)
	if j.st.Done() {
		r.Data = j.result
	}
	return r
}

func (m *Manager) Do(ctx context.Context, owner string, q p.Request) p.Response {
	switch q.Op {
	case "open", "start":
		return m.start(ctx, owner, q)
	case "list":
		return m.list(owner)
	}
	m.mu.RLock()
	j := m.jobs[q.ID]
	evictedOwner, evicted := m.evicted[q.ID]
	m.mu.RUnlock()
	if evicted && evictedOwner == owner {
		return p.Fail(p.Missing, "任务或会话已结束，结果和输出已因历史容量限制被淘汰")
	}
	if j == nil || j.owner != owner {
		return p.Fail(p.Missing, "任务或会话不存在、已过期或不属于此主控机")
	}
	j.mu.Lock()
	j.lastAccess = time.Now()
	if q.Op == "status" {
		defer j.mu.Unlock()
		return j.response()
	}
	if q.Op == "read" {
		j.mu.Unlock()
		return j.read(ctx, q)
	}
	if j.st.Done() {
		j.mu.Unlock()
		return p.Fail(p.Conflict, "进程已经退出")
	}
	if j.proc == nil && j.cancel != nil && q.Op != "kill" {
		j.mu.Unlock()
		return p.Fail(p.Unsupported, "此任务不接受终端输入")
	}
	if j.proc == nil && j.cancel == nil {
		j.mu.Unlock()
		return p.Fail(p.Busy, "任务仍在启动")
	}
	if q.Op == "detach" {
		if j.st.SessionID == "" {
			j.mu.Unlock()
			return p.Fail(p.Invalid, "仅持久会话可标记为空闲")
		}
		j.idle = true
		defer j.mu.Unlock()
		return j.response()
	}
	j.idle = false
	j.mu.Unlock()
	if q.Op == "kill" {
		if err := j.stop("terminated"); err != nil {
			return p.Fail(p.Failure, "%v", err)
		}
		select {
		case <-j.done:
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		return j.response()
	}
	if !j.stdin.TryLock() {
		return p.Fail(p.Busy, "同一会话正在处理上一个输入")
	}
	defer j.stdin.Unlock()
	if ctx.Err() != nil {
		return p.Fail(p.Failure, "请求已经取消")
	}
	j.mu.Lock()
	if j.st.Done() || j.stopping != "" {
		j.mu.Unlock()
		return p.Fail(p.Conflict, "进程正在停止或已经退出")
	}
	if q.Seq != j.st.LastInput+1 {
		j.mu.Unlock()
		return p.Fail(p.Conflict, "输入序号已变更，请先读取最新会话状态")
	}
	j.mu.Unlock()
	// Leave time for the final status to be published during Close.
	writeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var err error
	var n int
	switch q.Op {
	case "input":
		if len(q.Input) == 0 || len(q.Input) > p.MaxInput {
			return p.Fail(p.Invalid, "输入应为 1 到 %d 字节", p.MaxInput)
		}
		n, err = j.proc.WriteContext(writeCtx, q.Input)
	case "interrupt":
		err = j.proc.InterruptContext(writeCtx)
	case "resize":
		err = j.proc.Resize(q.Cols, q.Rows)
	case "eof":
		err = j.proc.CloseInput()
	default:
		return p.Fail(p.Invalid, "未知的任务操作")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	// A canceled OS write may have delivered a prefix (on Windows the byte
	// count can be unavailable). Consume the sequence to prevent replay.
	if (q.Op == "input" || q.Op == "interrupt") && err != nil && (n > 0 || writeCtx.Err() != nil) {
		j.st.LastInput = q.Seq
		res := p.Uncertain(q.RequestID)
		res.Status = j.response().Status
		if n > 0 {
			res.Error.Hint = fmt.Sprintf("已写入 %d/%d 字节，请核对输出，勿重发原输入", n, len(q.Input))
		}
		return res
	}
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return p.Fail(p.Unsupported, "%v", err)
		}
		return p.Fail(p.Failure, "%v", err)
	}
	j.st.LastInput = q.Seq
	return j.response()
}

// Absence of output does not imply an idle shell. Only a session explicitly
// detached at an idle prompt is eligible for the idle timeout.
func (m *Manager) Reap(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.trim(now)
	for _, j := range m.jobs {
		j.mu.Lock()
		if !j.st.Done() && j.idle && now.Sub(j.lastAccess) >= m.limits.Idle {
			_ = j.stopLocked("timeout")
		}
		j.mu.Unlock()
	}
}
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	all := make([]*job, 0, len(m.jobs))
	for _, j := range m.jobs {
		all = append(all, j)
	}
	m.mu.Unlock()
	for _, j := range all {
		_ = j.stop("terminated")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	for _, j := range all {
		select {
		case <-j.done:
		case <-ctx.Done():
			return
		}
	}
}
