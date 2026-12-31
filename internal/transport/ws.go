package transport

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/coder/websocket"
)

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
	ws.SetReadLimit(64 << 10)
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
