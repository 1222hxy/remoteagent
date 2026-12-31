package controller

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	p "remoteagent/internal/protocol"
)

func Run(ctx context.Context, l net.Listener, dir, file string, cfg config.Controller) error {
	defer l.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m, e := New(dir, file, cfg, cancel)
	if e != nil {
		return e
	}
	go m.maintain(ctx)
	err := control.Serve(ctx, l, "controller", m.Handle)
	cancel()
	m.mu.Lock()
	for _, item := range m.devices {
		item.router.Close()
	}
	m.mu.Unlock()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func (m *Manager) maintain(ctx context.Context) {
	if m.cfg.Discovery.Enabled {
		m.scan(ctx)
	}
	idle, _ := time.ParseDuration(m.cfg.Manager.Idle)
	ticker := time.NewTicker(min(idle/4, time.Second))
	defer ticker.Stop()
	for {
		now := time.Now()
		m.mu.Lock()
		inactive := m.calls == 0 && !m.resident && now.Sub(m.lastUsed) >= idle
		if inactive {
			m.mu.Unlock()
			m.shutdown()
			return
		}
		for _, item := range m.devices {
			if !item.probing && !now.Before(item.nextProbe) {
				item.probing = true
				go m.pulse(ctx, item, min(idle/2, 30*time.Second))
			}
		}
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// The authenticated heartbeat carries just an active-task bit for this
// controller. No hardware or other management tools run on a schedule.
func (m *Manager) pulse(ctx context.Context, item *device, interval time.Duration) {
	timeout, _ := time.ParseDuration(m.cfg.Routing.Timeout)
	ctx, stop := context.WithTimeout(ctx, timeout+time.Second)
	defer stop()
	res := item.router.Call(ctx, p.Request{Op: "probe"})
	var info struct {
		Active bool `json:"active_task"`
	}
	online := res.Error == nil && json.Unmarshal(res.Data, &info) == nil
	m.mu.Lock()
	defer m.mu.Unlock()
	item.probing = false
	if m.devices[item.cfg.Name] != item {
		return
	}
	now := time.Now()
	if online {
		item.backoff = 0
		if info.Active {
			m.lastUsed = now
		}
	} else {
		item.backoff = min(2*time.Minute, max(3*time.Second, 2*item.backoff))
		interval = item.backoff
	}
	item.nextProbe = now.Add(interval)
}
