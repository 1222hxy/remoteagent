package transport

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	p "remoteagent/internal/protocol"
)

// Bridge is an optional, local-only HTTP ingress for an administrator's
// fixed upstream. It feeds only ra-host's TLS listener, never a dial target.
type Bridge struct {
	token string
	ready chan net.Conn
	done  chan struct{}
	stop  sync.Once
	mu    sync.Mutex
	links map[string]*pollLink
	slots chan struct{}
}

// Renewed by long-polls, not by task output. Disconnects that lose the
// explicit close request must not hold a slot for the lifetime of a process.
type pollLink struct {
	net.Conn
	idle *time.Timer
}

const pollLease = 45 * time.Second

func NewBridge(secret string) (*Bridge, error) {
	if len(secret) < 32 {
		return nil, errors.New("网关需在 RA_ORIGIN_TOKEN 配置至少 32 字符的独立令牌")
	}
	return &Bridge{token: secret, ready: make(chan net.Conn), done: make(chan struct{}), links: make(map[string]*pollLink), slots: make(chan struct{}, 32)}, nil
}
func (b *Bridge) Accept() (net.Conn, error) {
	select {
	case <-b.done:
		return nil, net.ErrClosed
	case c := <-b.ready:
		return c, nil
	}
}
func (b *Bridge) Close() error {
	b.stop.Do(func() {
		close(b.done)
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, c := range b.links {
			_ = c.Close()
		}
	})
	return nil
}
func (b *Bridge) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

// net/http briefly interrupts its background read between requests by
// setting a past deadline. A deadline on websocket.NetConn permanently
// closes an active read. Keep the server's read deadlines on a local pipe
// so the next request can reuse the same authenticated connection.
type wsServerConn struct {
	net.Conn
	input net.Conn
}

func newWSServerConn(ws *websocket.Conn) net.Conn {
	wire := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	input, sink := net.Pipe()
	go func() {
		defer sink.Close()
		_, _ = io.Copy(sink, wire)
	}()
	return &wsServerConn{Conn: wire, input: input}
}

func (c *wsServerConn) Read(p []byte) (int, error)        { return c.input.Read(p) }
func (c *wsServerConn) SetReadDeadline(t time.Time) error { return c.input.SetReadDeadline(t) }
func (c *wsServerConn) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}
func (c *wsServerConn) Close() error {
	_ = c.input.Close()
	return c.Conn.Close()
}

type managed struct {
	net.Conn
	once    sync.Once
	cleanup func()
}

func (c *managed) Close() error {
	c.once.Do(c.cleanup)
	return c.Conn.Close()
}
func (b *Bridge) admit(ctx context.Context, c net.Conn, cleanup func()) bool {
	select {
	case b.slots <- struct{}{}:
	default:
		_ = c.Close()
		cleanup()
		return false
	}
	conn := &managed{Conn: c, cleanup: func() { <-b.slots; cleanup() }}
	select {
	case b.ready <- conn:
		return true
	case <-b.done:
	case <-ctx.Done():
	}
	conn.Close()
	return false
}
func (b *Bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+b.token)) != 1 {
		http.Error(w, "unauthorized", 401)
		return
	}
	if r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/v1/ws" {
		ws, e := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
		if e != nil {
			return
		}
		b.admit(r.Context(), newWSServerConn(ws), func() {})
		return
	}
	if r.Method != "POST" || r.URL.Path != "/v1/link" {
		http.NotFound(w, r)
		return
	}
	id, action := r.Header.Get("X-RA-Link"), r.Header.Get("X-RA-Action")
	if action == "open" {
		id = p.NewID()
		app, stream := net.Pipe()
		b.mu.Lock()
		link := &pollLink{Conn: stream, idle: time.AfterFunc(pollLease, func() { _ = stream.Close() })}
		b.links[id] = link
		b.mu.Unlock()
		if !b.admit(r.Context(), app, func() {
			stream.Close()
			b.mu.Lock()
			link.idle.Stop()
			delete(b.links, id)
			b.mu.Unlock()
		}) {
			http.Error(w, "busy", 503)
			return
		}
		w.Header().Set("X-RA-Link", id)
		w.WriteHeader(http.StatusCreated)
		return
	}
	b.mu.Lock()
	stream := b.links[id]
	if stream != nil && (action == "read" || action == "write") {
		stream.idle.Reset(pollLease)
	}
	b.mu.Unlock()
	if stream == nil {
		http.Error(w, "link unavailable", 404)
		return
	}
	if action == "read" || action == "write" {
		// An interrupted transfer has no safe acknowledgement boundary.
		// Wake pending I/O immediately, even if the close request is lost.
		stop := context.AfterFunc(r.Context(), func() { _ = stream.Close() })
		defer stop()
	}
	switch action {
	case "write":
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if e != nil || len(data) == 0 {
			http.Error(w, "invalid body", 400)
			return
		}
		_ = stream.SetWriteDeadline(time.Now().Add(15 * time.Second))
		if _, e = stream.Write(data); e != nil {
			stream.Close()
			http.Error(w, "link closed", 410)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "read":
		buf := make([]byte, 64<<10)
		_ = stream.SetReadDeadline(time.Now().Add(15 * time.Second))
		n, e := stream.Read(buf)
		if n > 0 {
			w.Header().Set("Content-Type", "application/octet-stream")
			if _, err := w.Write(buf[:n]); err != nil {
				stream.Close()
			}
			return
		}
		if ne, ok := e.(net.Error); ok && ne.Timeout() {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Error(w, "link closed", 410)
	case "close":
		stream.Close()
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "invalid action", 400)
	}
}
