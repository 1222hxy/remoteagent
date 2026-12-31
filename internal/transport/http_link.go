package transport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	p "remoteagent/internal/protocol"
)

// The ordinary HTTPS adapter uses separate upload and long-poll requests.
// The payload is the existing TLS stream. An uncertain transfer closes the
// connection. No HTTP body or terminal input is automatically replayed.
type httpLink struct {
	endpoint *endpoint
	id       string
}

func (l *httpLink) exchange(ctx context.Context, action string, data []byte) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, "POST", l.endpoint.url, bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	req.Header = l.endpoint.headers.Clone()
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-RA-Action", action)
	if l.id != "" {
		req.Header.Set("X-RA-Link", l.id)
	}
	resp, e := l.endpoint.http.Do(req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, relayError(resp.StatusCode)
	}
	if action == "open" {
		if resp.StatusCode == http.StatusNoContent && l.endpoint.host {
			if l.endpoint.accepted != nil {
				l.endpoint.accepted()
			}
			return nil, errWaiting
		}
		l.id = resp.Header.Get("X-RA-Link")
		if resp.StatusCode != http.StatusCreated || !p.ValidID(l.id) {
			return nil, fmt.Errorf("无效的通道标识")
		}
		if l.endpoint.accepted != nil {
			l.endpoint.accepted()
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (64<<10)+1))
	if len(body) > 64<<10 {
		return nil, fmt.Errorf("中转返回的内容超过限制")
	}
	return body, err
}

func (ep *endpoint) dialHTTP(ctx context.Context) (net.Conn, error) {
	l := &httpLink{endpoint: ep}
	if _, err := l.exchange(ctx, "open", nil); err != nil {
		return nil, err
	}
	app, stream := net.Pipe()
	life, end := context.WithCancel(context.Background())
	cleanup := sync.OnceFunc(func() {
		end()
		stream.Close()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, _ = l.exchange(ctx, "close", nil)
		}()
	})
	go func() {
		defer cleanup()
		buf := make([]byte, 64<<10)
		for {
			n, e := stream.Read(buf)
			if e != nil {
				return
			}
			if _, err := l.exchange(life, "write", buf[:n]); err != nil {
				return
			}
		}
	}()
	go func() {
		defer cleanup()
		for {
			buf, e := l.exchange(life, "read", nil)
			if e != nil {
				return
			}
			if len(buf) == 0 {
				continue
			}
			if _, e = stream.Write(buf); e != nil {
				return
			}
		}
	}()
	return &managed{Conn: app, cleanup: cleanup}, nil
}
