// Package host is the device-side boundary. No transport can directly start
// a process, choose the execution account or confer authorization.
package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
	"remoteagent/internal/tools"
	"remoteagent/internal/version"
)

type receipt struct {
	digest   [32]byte
	at       time.Time
	jobID    string
	ready    chan struct{}
	response p.Response
}
type Engine struct {
	LAN       func() string
	Key       *identity.Key
	Grants    *identity.Grants
	jobs      *session.Manager
	activity  *activityLog
	software  softwareCache
	audit     *auditLog
	fileWrite sync.Mutex
	limits    session.Limits
	launch    sync.RWMutex // Revocation is a barrier for process admission.
	mu        sync.Mutex
	receipts  map[string]*receipt
	// All configured paths share the same controller pin and revocation state.
	controller string
	revoked    atomic.Bool
	// Active calls can be cut off locally without stopping another peer.
	peers map[string]map[*connection]bool
}

func New(k *identity.Key, g *identity.Grants, limits session.Limits) *Engine {
	return &Engine{Key: k, Grants: g, jobs: session.New(limits), limits: limits, receipts: make(map[string]*receipt), peers: make(map[string]map[*connection]bool)}
}

func NewPinned(k *identity.Key, g *identity.Grants, limits session.Limits, controller string) (*Engine, error) {
	if !identity.ValidID(controller) || k.ID == controller {
		return nil, errors.New("需要与目标机不同的有效主控指纹")
	}
	h := New(k, g, limits)
	h.controller = controller
	return h, nil
}

func (h *Engine) permitted(peer string) bool {
	return h.controller == "" || (h.controller == peer && !h.revoked.Load())
}
func (h *Engine) Close() {
	h.jobs.Close()
	if h.audit != nil {
		h.audit.close()
	}
}
func (h *Engine) Collect(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			h.collect(now)
		}
	}
}

func (h *Engine) collect(now time.Time) {
	h.jobs.Reap(now)
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, r := range h.receipts {
		if r.at.IsZero() || now.Sub(r.at) < h.limits.Retain {
			continue
		}
		// A start receipt must survive as long as its job, including the
		// result retention period measured from the end of the process.
		if r.jobID == "" || !h.jobs.Has(r.jobID) {
			delete(h.receipts, id)
		}
	}
}

func (h *Engine) call(ctx context.Context, peer string, q p.Request) p.Response {
	if ctx.Err() != nil || !h.permitted(peer) {
		return p.Fail(p.Denied, "主控未获授权或授权已撤销")
	}
	if q.Version != p.Version {
		return p.Fail(p.Unsupported, "协议版本不匹配")
	}
	if q.Op == "pair" {
		h.launch.RLock()
		defer h.launch.RUnlock()
		if ctx.Err() != nil || !h.permitted(peer) {
			return p.Fail(p.Denied, "授权已撤销")
		}
		if err := h.Grants.Pair(peer, q.Code); err != nil {
			return p.Fail(p.Denied, "配对码无效、已使用或过期")
		}
		return p.OK(map[string]string{"paired": peer})
	}
	if !h.Grants.Contains(peer) {
		return p.Fail(p.Denied, "设备尚未配对或授权已撤销")
	}
	if q.Op == "probe" {
		name, _ := os.Hostname()
		var lan string
		if h.LAN != nil {
			lan = h.LAN()
		}
		return p.OK(map[string]any{
			"id": h.Key.ID, "hostname": name, "os": runtime.GOOS, "arch": runtime.GOARCH,
			"active_task": h.jobs.HasActiveTask(peer), "host_version": version.Current, "lan": lan,
		})
	}
	if !q.Mutating() && q.Op != "lookup" {
		if q.Op == "tools" {
			return runTools(ctx, q)
		}
		return h.jobs.Do(ctx, peer, q)
	}
	return h.withReceipt(ctx, peer, q, func() p.Response {
		if ctx.Err() != nil || !h.permitted(peer) || !h.Grants.Contains(peer) {
			return p.Fail(p.Denied, "连接已关闭或授权已撤销")
		}
		if q.Op == "tools" {
			return runTools(ctx, q)
		}
		return h.jobs.Do(ctx, peer, q)
	})
}

// withReceipt deduplicates a mutation for one owner. The caller supplies
// both the operation and its admission check, run under the launch barrier.
func (h *Engine) withReceipt(ctx context.Context, peer string, q p.Request, execute func() p.Response) p.Response {
	if !p.ValidID(q.RequestID) {
		return p.Fail(p.Invalid, "需要有效的 request_id")
	}
	// One receipt per authenticated principal and logical request, across all routes.
	key := peer + ":" + q.RequestID
	raw, _ := json.Marshal(q)
	digest := sha256.Sum256(raw)
	h.mu.Lock()
	existing := h.receipts[key]
	if existing != nil {
		h.mu.Unlock()
		if q.Op != "lookup" && existing.digest != digest {
			return p.Fail(p.Conflict, "请求编号已用于不同的操作")
		}
		select {
		case <-ctx.Done():
			return p.Uncertain(q.RequestID)
		case <-time.After(2 * time.Second):
			return p.Fail(p.Busy, "原请求处理中，请按请求编号稍后查询")
		case <-existing.ready:
			return existing.response
		}
	}
	if q.Op == "lookup" {
		h.mu.Unlock()
		return p.Uncertain(q.RequestID)
	}
	if len(h.receipts) >= 16384 {
		h.mu.Unlock()
		return p.Fail(p.Busy, "请求记录已满，请等旧记录过期")
	}
	r := &receipt{digest: digest, ready: make(chan struct{})}
	h.receipts[key] = r
	h.mu.Unlock()

	starting := q.Op == "open" || q.Op == "start"
	if starting {
		h.launch.RLock()
		defer h.launch.RUnlock()
	}
	res := execute()
	// Never memoize large outputs from ordinary read-only tools.
	saved := res
	if len(saved.Data) > 4096 {
		saved = p.OK(map[string]bool{"completed": true, "query_again_for_data": true})
	}
	h.mu.Lock()
	if starting && res.Status != nil {
		r.jobID = res.Status.ID()
	}
	r.response = saved
	r.at = time.Now()
	close(r.ready)
	h.mu.Unlock()
	return res
}

func runTools(ctx context.Context, q p.Request) p.Response {
	payload, err := tools.Run(ctx, tools.Request{Name: q.Name, Action: q.Action, Args: q.Args, Confirm: q.Confirm})
	switch {
	case errors.Is(err, tools.ErrConfirmationRequired):
		return p.Fail(p.Confirmation, "%s", err)
	case err != nil:
		return p.Fail(tools.ErrorCode(err), "%s", err)
	}
	return p.OK(payload)
}
