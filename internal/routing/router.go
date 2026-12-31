// Package routing selects one administrator-approved path to a pinned device.
package routing

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/transport"
)

type Path struct {
	Kind    string `json:"kind"`
	Address string `json:"address"`
	Online  bool   `json:"online"`
	Latency int64  `json:"latency_ms"`
	Problem string `json:"problem,omitempty"`
	Active  bool   `json:"active"`
	client  *transport.Client
}
type Router struct {
	mu       sync.Mutex
	paths    []Path
	selected int
	timeout  time.Duration
	retired  bool
}

func New(c config.Controller, d config.Device, k *identity.Key) (*Router, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	timeout, _ := time.ParseDuration(c.Routing.Timeout)
	r := &Router{selected: -1, timeout: timeout}
	mode := d.Mode
	if mode == "" {
		mode = c.Routing.Mode
	}
	order := c.Routing.Priority
	if mode != "auto" {
		order = []string{mode}
	}
	for _, kind := range order {
		for _, route := range d.Routes {
			if route.Kind != kind {
				continue
			}
			cl, err := transport.NewClient(k, d.Pin, route)
			if err != nil {
				return nil, err
			}
			r.paths = append(r.paths, Path{Kind: kind, Address: route.Address, client: cl})
		}
	}
	if len(r.paths) == 0 {
		return nil, fmt.Errorf("没有可用的已配置通道，请检查优先级或锁定项")
	}
	return r, nil
}
func (r *Router) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.retired = true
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

// probe is called with r.mu held. Complete early once all higher-priority
// choices have been decided. A manual status check waits for every route.
func (r *Router) probe(ctx context.Context, all bool, failed *transport.Client) (*transport.Client, *p.Fault) {
	if r.retired {
		return nil, &p.Fault{Code: p.Unreachable, Message: "设备设置已改变"}
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	ch := make(chan probeResult, len(r.paths))
	pending := make([]bool, len(r.paths))
	for i, path := range r.paths {
		pending[i] = true
		r.paths[i].Online = false
		r.paths[i].Active = false
		r.paths[i].Problem = "未完成"
		r.paths[i].Latency = 0
		go func() {
			start := time.Now()
			res, e := path.client.Call(ctx, p.Request{Op: "probe"})
			ch <- probeResult{i, res, e, time.Since(start)}
		}()
	}
	best := -1
	fallback := -1
	var rejected bool
wait:
	for range r.paths {
		select {
		case reply := <-ch:
			pending[reply.i] = false
			path := &r.paths[reply.i]
			path.Latency = reply.elapsed.Milliseconds()
			switch {
			case errors.Is(reply.err, identity.ErrIdentity):
				rejected = true
				path.Problem = "目标机身份不符"
			case reply.err != nil:
				path.Problem = reply.err.Error()
			case reply.r.Error != nil:
				path.Problem = reply.r.Error.Message
				if reply.r.Error.Code == p.Denied {
					rejected = true
				}
			default:
				path.Online = true
				path.Problem = ""
				if path.client == failed {
					fallback = reply.i
				} else if best == -1 || reply.i < best {
					best = reply.i
				}
			}
			if !all && best >= 0 {
				for i := 0; i < best; i++ {
					if pending[i] && r.paths[i].client != failed {
						continue wait
					}
				}
				break wait
			}
		case <-ctx.Done():
			for i, waiting := range pending {
				if waiting {
					r.paths[i].Problem = "探测超时"
				}
			}
			break wait
		}
	}
	// A small probe can succeed on a route that just lost a real request.
	// Reuse it only if no independently verified alternative is available.
	if best < 0 {
		best = fallback
	}
	r.selected = best
	if best < 0 {
		if rejected {
			return nil, &p.Fault{Code: p.Denied, Message: "无法核验目标机或主控机尚未获授权", Hint: "请核对设备指纹和配对状态。"}
		}
		return nil, &p.Fault{Code: p.Unreachable, Message: "无法连接到已配对的目标机", Hint: "检查设备在线状态及通道配置，运行 route status 查看详情。"}
	}
	r.paths[best].Active = true
	return r.paths[best].client, nil
}
func (r *Router) Status(ctx context.Context) p.Response {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, fault := r.probe(ctx, true, nil)
	out := p.OK(r.paths)
	out.Error = fault
	return out
}
func (r *Router) choose(ctx context.Context, failed *transport.Client) (*transport.Client, *p.Fault) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.retired && r.selected >= 0 && r.paths[r.selected].client != failed {
		return r.paths[r.selected].client, nil
	}
	return r.probe(ctx, false, failed)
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
	c, f := r.choose(ctx, nil)
	if f != nil {
		return p.Response{Version: p.Version, Error: f}
	}
	result, e := r.exchange(ctx, c, q)
	if e == nil {
		return result
	}
	// Discard a failed path. Search for the original receipt, never submit
	// another state-changing request, even if the original host restarted.
	next, f := r.choose(ctx, c)
	if q.Mutating() {
		if f != nil {
			return p.Uncertain(q.RequestID)
		}
		lookup := p.Request{Op: "lookup", RequestID: q.RequestID}
		v, e := r.exchange(ctx, next, lookup)
		if e != nil {
			return p.Uncertain(q.RequestID)
		}
		return v
	}
	if f != nil {
		return p.Response{Version: p.Version, Error: f}
	}
	result, e = r.exchange(ctx, next, q)
	if e != nil {
		return p.Fail(p.Unreachable, "备用连接也已中断")
	}
	return result
}
