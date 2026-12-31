package controller

import (
	"context"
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
	ticker := time.NewTicker(min(idle, time.Second))
	defer ticker.Stop()
	var next time.Time
	for {
		now := time.Now()
		m.mu.Lock()
		inactive := m.calls == 0 && !m.resident && now.Sub(m.lastUsed) >= idle
		if inactive {
			m.mu.Unlock()
			m.shutdown()
			return
		}
		if !now.Before(next) {
			next = now.Add(30 * time.Second)
			for _, item := range m.devices {
				go func() {
					// Lightweight authenticated reachability only. Never call a
					// monitoring tool or launch a remote command in the background.
					timeout, _ := time.ParseDuration(m.cfg.Routing.Timeout)
					pulse, stop := context.WithTimeout(ctx, timeout+time.Second)
					defer stop()
					item.router.Call(pulse, p.Request{Op: "probe"})
				}()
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
