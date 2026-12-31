package transport

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/identity"
)

// Meeting is an in-process handoff to the existing, peer-pinned TLS server.
// Accept never binds a network port. Closing the listener or cancelling
// the host context stops all pending offers and reconnect attempts.
type Meeting struct {
	ctx      context.Context
	stop     context.CancelFunc
	incoming chan net.Conn
	offers   sync.WaitGroup
	slots    chan struct{}
}

type meetingAddr struct{}

func (meetingAddr) Network() string { return "remoteagent" }
func (meetingAddr) String() string  { return "local session" }

func Meet(parent context.Context, hostID, controllerID string, routes []config.Route, report func(string, error)) (*Meeting, error) {
	return MeetWithTokens(parent, hostID, controllerID, routes, os.Getenv, func(kind string, err error) {
		if report != nil && err != nil {
			report(kind, err)
		}
	})
}

// MeetWithTokens also accepts credentials supplied interactively, without
// exposing them in the host process environment. A nil error signals that
// the relay accepted an offer, before a controller has necessarily joined.
func MeetWithTokens(parent context.Context, hostID, controllerID string, routes []config.Route, token func(string) string, report func(string, error)) (*Meeting, error) {
	if !identity.ValidID(hostID) || !identity.ValidID(controllerID) || hostID == controllerID || len(routes) == 0 {
		return nil, errors.New("需要有效的目标和主控指纹及中转入口")
	}
	endpoints := make([]*endpoint, 0, len(routes))
	for _, r := range routes {
		ep, err := newEndpoint(r, hostID, controllerID, token(r.TokenEnv), true)
		if err != nil {
			return nil, err
		}
		endpoints = append(endpoints, ep)
	}
	ctx, cancel := context.WithCancel(parent)
	m := &Meeting{ctx: ctx, stop: cancel, incoming: make(chan net.Conn), slots: make(chan struct{}, 32)}
	for i, ep := range endpoints {
		kind := routes[i].Kind
		m.offers.Go(func() {
			defer ep.closeIdle()
			m.offer(kind, ep, report)
		})
	}
	return m, nil
}

func Rejected(err error) bool { return errors.Is(err, errCredentials) }

func (m *Meeting) Accept() (net.Conn, error) {
	select {
	case <-m.ctx.Done():
		return nil, net.ErrClosed
	case c := <-m.incoming:
		return c, nil
	}
}
func (m *Meeting) Addr() net.Addr { return meetingAddr{} }
func (m *Meeting) Close() error {
	m.stop()
	m.offers.Wait()
	return nil
}

func (m *Meeting) offer(kind string, ep *endpoint, report func(string, error)) {
	delay := time.Duration(0)
	accepted := false
	if report != nil {
		ep.accepted = func() {
			accepted = true
			report(kind, nil)
		}
	}
	for m.ctx.Err() == nil {
		select {
		case <-m.ctx.Done():
			return
		case m.slots <- struct{}{}:
		}
		accepted = false
		c, err := ep.connect(m.ctx)
		if err != nil {
			<-m.slots
			if m.ctx.Err() != nil {
				return
			}
			if errors.Is(err, errWaiting) {
				delay = 0
				continue
			}
			if report != nil && (accepted || delay == 0 || errors.Is(err, errCredentials)) {
				report(kind, err)
			}
			if errors.Is(err, errCredentials) {
				return
			}
			delay = min(15*time.Second, max(time.Second, delay*2))
			select {
			case <-m.ctx.Done():
				return
			case <-time.After(delay):
			}
			continue
		}
		delay = 0
		live := &managed{Conn: c, cleanup: func() { <-m.slots }}
		select {
		case <-m.ctx.Done():
			live.Close()
			return
		case m.incoming <- live:
		}
	}
}
