// Package routing selects one administrator-approved path to a pinned device.
package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/transport"
)

type Path struct {
	Kind    string `json:"kind"`
	Mode    string `json:"mode"`
	Address string `json:"address"`
	Online  bool   `json:"online"`
	Latency int64  `json:"latency_ms"`
	Problem string `json:"problem,omitempty"`
	Active  bool   `json:"active"`
	client  *transport.Client
}
type Router struct {
	mu       sync.Mutex
	paths    []Path // Immutable after New, direct paths first.
	direct   int
	selected *transport.Client
	timeout  time.Duration
	retired  bool
}

func New(c config.Controller, d config.Device, k *identity.Key) (*Router, error) {
	return NewIn("", c, d, k)
}
func NewIn(dir string, c config.Controller, d config.Device, k *identity.Key) (*Router, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	timeout, _ := time.ParseDuration(c.Routing.Timeout)
	r := &Router{timeout: timeout}
	mode := d.Mode
	if mode == "" {
		mode = c.Routing.Mode
	}
	order := c.Routing.Priority
	if mode != "auto" {
		order = []string{mode}
	}
	var relays []Path
	for _, kind := range order {
		for _, route := range d.Routes {
			if route.Kind != kind {
				continue
			}
			for _, leg := range route.Legs() {
				cl, err := transport.NewClientIn(dir, k, d.Pin, leg)
				if err != nil {
					return nil, err
				}
				if leg.Relay != "" {
					relays = append(relays, Path{Kind: kind, Mode: "relay", Address: leg.Relay, client: cl})
				} else {
					r.paths = append(r.paths, Path{Kind: kind, Mode: "direct", Address: leg.Address, client: cl})
				}
			}
		}
	}
	r.direct = len(r.paths)
	r.paths = append(r.paths, relays...)
	if len(r.paths) == 0 {
		return nil, fmt.Errorf("没有可用的已配置通道，请检查优先级或锁定项")
	}
	return r, nil
}
func (r *Router) Close() {
	r.mu.Lock()
	r.retired = true
	r.mu.Unlock()
	for _, path := range r.paths {
		path.client.Close()
	}
}

type probeResult struct {
	i       int
	r       p.Response
	err     error
	elapsed time.Duration
}

type selection struct {
	client *transport.Client
	reply  p.Response
}

type purpose int

const (
	normal purpose = iota
	heartbeat
	report
	pairing
)

// Probe one priority tier on a private snapshot. The failed client is a
// last resort even if its small probe succeeds after losing a real request.
func (r *Router) probe(ctx context.Context, paths []Path, why purpose, failed *transport.Client) (chosen, fallback selection, rejected bool) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	ch := make(chan probeResult, len(paths))
	pending := make([]bool, len(paths))
	for i, path := range paths {
		pending[i] = true
		go func() {
			start := time.Now()
			res, e := path.client.Call(ctx, p.Request{Op: "probe"})
			ch <- probeResult{i, res, e, time.Since(start)}
		}()
	}
	best := -1
wait:
	for range paths {
		select {
		case reply := <-ch:
			pending[reply.i] = false
			path := &paths[reply.i]
			path.Latency = reply.elapsed.Milliseconds()
			switch {
			case errors.Is(reply.err, identity.ErrIdentity):
				rejected = true
				path.Problem = "目标机身份不符"
			case reply.err != nil:
				path.Problem = reply.err.Error()
			case reply.r.Error != nil && !(why == pairing && reply.r.Error.Code == p.Denied):
				path.Problem = reply.r.Error.Message
				if reply.r.Error.Code == p.Denied {
					rejected = true
				}
			default:
				path.Online = true
				if path.client == failed {
					fallback = selection{path.client, reply.r}
				} else if best == -1 || reply.i < best {
					best = reply.i
					chosen = selection{path.client, reply.r}
				}
			}
			if why != report && best >= 0 {
				for i := 0; i < best; i++ {
					if pending[i] && paths[i].client != failed {
						continue wait
					}
				}
				break wait
			}
		case <-ctx.Done():
			for i, waiting := range pending {
				if waiting {
					paths[i].Problem = "探测超时"
				}
			}
			break wait
		}
	}
	return chosen, fallback, rejected
}

// Never hold the router mutex across network I/O. In particular a heartbeat
// checking for restored direct connectivity must not stop an active session.
func (r *Router) choose(ctx context.Context, why purpose, failed *transport.Client) (selection, []Path) {
	r.mu.Lock()
	previous, retired := r.selected, r.retired
	r.mu.Unlock()
	if retired {
		return selection{reply: p.Fail(p.Unreachable, "设备设置已改变")}, nil
	}
	if why == normal && previous != nil && previous != failed {
		return selection{client: previous}, nil
	}
	paths := slices.Clone(r.paths)
	for i := range paths {
		if addr, auto := paths[i].client.LAN(); auto {
			paths[i].Address = addr
		}
	}
	groups := [][]Path{paths[:r.direct], paths[r.direct:]}
	if why == report {
		groups = [][]Path{paths}
	}
	var chosen, fallback selection
	var rejected bool
	for _, group := range groups {
		if len(group) == 0 || ctx.Err() != nil {
			continue
		}
		best, retry, denied := r.probe(ctx, group, why, failed)
		rejected = rejected || denied
		if best.client != nil {
			chosen = best
			break
		}
		if retry.client != nil {
			fallback = retry
		}
	}
	if chosen.client == nil {
		chosen = fallback
	}
	if chosen.client != nil {
		var info struct{ LAN string }
		if json.Unmarshal(chosen.reply.Data, &info) == nil && config.PrivateAddress(info.LAN) {
			for _, path := range paths[:r.direct] {
				path.client.UpdateLAN(info.LAN)
			}
		}
	}
	if chosen.client == nil {
		chosen.reply = p.Fail(p.Unreachable, "无法连接到目标机，请检查设备及通道配置")
		if rejected {
			chosen.reply = p.Fail(p.Denied, "无法核验目标机或主控机尚未获授权，请核对设备指纹和配对状态")
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.retired {
		return selection{reply: p.Fail(p.Unreachable, "设备设置已改变")}, nil
	}
	if r.selected == previous && ctx.Err() == nil {
		r.selected = chosen.client
	}
	return chosen, paths
}

func (r *Router) Status(ctx context.Context) p.Response {
	chosen, paths := r.choose(ctx, report, nil)
	for i := range paths {
		paths[i].Active = paths[i].client == chosen.client
	}
	out := p.OK(paths)
	out.Error = chosen.reply.Error
	return out
}

// Heartbeat re-evaluates direct paths even while a relay is in use. Reuse
// the successful probe's response for the manager's activity check.
func (r *Router) Heartbeat(ctx context.Context) p.Response {
	chosen, paths := r.choose(ctx, heartbeat, nil)
	// Report only the winning leg, excluding other path timeouts.
	for i := range paths {
		if paths[i].client == chosen.client && chosen.client != nil {
			ms := paths[i].Latency
			chosen.reply.LatencyMS = &ms
			break
		}
	}
	return chosen.reply
}

// Pair first verifies the pinned device without a secret. An access denial
// from that device is expected before enrollment. Send the code only once.
func (r *Router) Pair(ctx context.Context, code string) p.Response {
	chosen, _ := r.choose(ctx, pairing, nil)
	if chosen.client == nil {
		return chosen.reply
	}
	if ctx.Err() != nil {
		return p.Fail(p.Unreachable, "配对探测已取消，未发送配对码")
	}
	res, err := chosen.client.Call(ctx, p.Request{Op: "pair", Code: code})
	if errors.Is(err, identity.ErrIdentity) {
		return p.Fail(p.Denied, "拒绝向指纹不匹配的目标机发送配对码")
	}
	if err != nil {
		return p.Fail(p.Unknown, "未收到配对回执，未重发配对码。请在目标机上执行 ra-host peers 核对授权。")
	}
	return res
}

// A connected socket can stop delivering bytes without closing. Leave time
// for another route and a receipt lookup within a single CLI invocation.
func (r *Router) exchange(ctx context.Context, c *transport.Client, q p.Request) (p.Response, error) {
	wait := max(5*time.Second, 2*r.timeout)
	switch q.Op {
	case "probe":
		wait = r.timeout
	case "read":
		wait += time.Duration(min(max(q.WaitMS, 0), 5000)) * time.Millisecond
	case "tools":
		// Some system tools wait for a package manager or operating system.
		wait = 150 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	return c.Call(ctx, q)
}

func (r *Router) Call(ctx context.Context, q p.Request) p.Response {
	if q.Op == "pair" {
		return r.Pair(ctx, q.Code)
	}
	if q.Op == "probe" {
		res := r.Heartbeat(ctx)
		res.RequestID = q.RequestID
		return res
	}
	first, _ := r.choose(ctx, normal, nil)
	if first.client == nil {
		return first.reply
	}
	result, e := r.exchange(ctx, first.client, q)
	if e == nil {
		return result
	}
	// When connection setup failed we can submit for the first time on
	// the alternate path. After a possible send, only look up the receipt.
	next, _ := r.choose(ctx, normal, first.client)
	if q.Mutating() && !errors.Is(e, transport.ErrNotSent) {
		if next.client == nil {
			return p.Uncertain(q.RequestID)
		}
		lookup := p.Request{Op: "lookup", RequestID: q.RequestID}
		v, e := r.exchange(ctx, next.client, lookup)
		if e != nil {
			return p.Uncertain(q.RequestID)
		}
		return v
	}
	if next.client == nil {
		return next.reply
	}
	result, e = r.exchange(ctx, next.client, q)
	if e != nil {
		if q.Mutating() && !errors.Is(e, transport.ErrNotSent) {
			return p.Uncertain(q.RequestID)
		}
		return p.Fail(p.Unreachable, "备用连接也已中断")
	}
	return result
}
