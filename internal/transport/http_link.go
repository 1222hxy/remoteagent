package transport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	p "remoteagent/internal/protocol"
)

// The ordinary HTTPS adapter uses separate upload and long-poll requests.
// The payload is the existing TLS stream. An uncertain transfer closes the
// connection. No HTTP body or terminal input is automatically replayed.
type httpLink struct {
	url, token, id string
	client         *http.Client
}

func (l *httpLink) exchange(ctx context.Context, action string, data []byte) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, "POST", l.url, bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+l.token)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-RA-Action", action)
	if l.id != "" {
		req.Header.Set("X-RA-Link", l.id)
	}
	resp, e := l.client.Do(req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Web API 通道返回 HTTP %d", resp.StatusCode)
	}
	if action == "open" {
		l.id = resp.Header.Get("X-RA-Link")
		if !p.ValidID(l.id) {
			return nil, fmt.Errorf("无效的通道标识")
		}
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}
func dialHTTP(ctx context.Context, origin, token string) (net.Conn, error) {
	l := &httpLink{url: strings.TrimRight(origin, "/") + "/v1/link", token: token, client: &http.Client{CheckRedirect: noRedirect, Timeout: 25 * time.Second}}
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
