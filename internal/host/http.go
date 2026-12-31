package host

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"time"

	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

type connection struct {
	conn   net.Conn
	cancel context.CancelFunc
	peer   string // guarded by Engine.mu
}
type connectionKey struct{}

const responseWriteTimeout = 30 * time.Second

// Revoke blocks subsequent requests on all channels, including reused connections.
func (h *Engine) Revoke(peer string) error {
	// Wait for already-admitted launches. Queued launches must recheck the
	// grant after it is removed. Never hold this lock while closing sockets.
	h.launch.Lock()
	h.mu.Lock()
	if err := h.Grants.Set(peer, false); err != nil {
		h.mu.Unlock()
		h.launch.Unlock()
		return err
	}
	if peer == h.controller {
		h.revoked.Store(true)
	}
	active := h.peers[peer]
	delete(h.peers, peer)
	h.mu.Unlock()
	h.launch.Unlock()
	for c := range active {
		c.cancel()
		if t, ok := c.conn.(*tls.Conn); ok {
			_ = t.NetConn().Close()
		} else {
			_ = c.conn.Close()
		}
	}
	return nil
}

func (h *Engine) Serve(ctx context.Context, listener net.Listener) error {
	if h.controller != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, h.until)
		defer cancel()
	}
	connections := map[net.Conn]*connection{}
	srv := &http.Server{
		ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 20 * time.Second, IdleTimeout: 90 * time.Second,
		WriteTimeout:   responseWriteTimeout,
		MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			child, cancel := context.WithCancel(ctx)
			c := &connection{conn: conn, cancel: cancel}
			h.mu.Lock()
			connections[conn] = c
			h.mu.Unlock()
			return context.WithValue(child, connectionKey{}, c)
		},
		ConnState: func(conn net.Conn, st http.ConnState) {
			if st != http.StateClosed && st != http.StateHijacked {
				return
			}
			h.mu.Lock()
			if c := connections[conn]; c != nil {
				c.cancel()
				delete(h.peers[c.peer], c)
				if len(h.peers[c.peer]) == 0 {
					delete(h.peers, c.peer)
				}
				delete(connections, conn)
			}
			h.mu.Unlock()
		},
		Handler: http.HandlerFunc(h.handle),
	}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	defer srv.Close()
	cfg := h.Key.ServerTLS()
	if h.controller != "" {
		verify := cfg.VerifyConnection
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if err := verify(cs); err != nil {
				return err
			}
			id, err := identity.Peer(cs)
			if err != nil || !h.permitted(id) {
				return identity.ErrIdentity
			}
			return nil
		}
	}
	return srv.Serve(tls.NewListener(listener, cfg))
}

func (h *Engine) handle(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || r.Method != "POST" || r.URL.Path != "/v1/call" || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	peer, err := identity.Peer(*r.TLS)
	if err != nil {
		http.Error(w, "unauthorized", 403)
		return
	}
	c := r.Context().Value(connectionKey{}).(*connection)
	h.mu.Lock()
	if c.peer == "" {
		c.peer = peer
		if h.peers[peer] == nil {
			h.peers[peer] = make(map[*connection]bool)
		}
		h.peers[peer][c] = true
	}
	h.mu.Unlock()
	var q p.Request
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, p.MaxRequest))
	if err != nil || store.Decode(data, &q) != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	// The server timeout starts at request headers. Give a long operation
	// (e.g. package installation) its own execution time, then bound delivery.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	resp := h.call(r.Context(), peer, q)
	if r.Context().Err() != nil {
		return
	}
	resp.RequestID = q.RequestID
	_ = rc.SetWriteDeadline(time.Now().Add(responseWriteTimeout))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(resp)
}
