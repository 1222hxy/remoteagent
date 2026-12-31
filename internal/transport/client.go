// Package transport connects the controller to one fixed, verified target.
// Every route carries the same end-to-end TLS connection to ra-host.
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"

	"remoteagent/internal/config"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
)

type Client struct {
	route  config.Route
	client *http.Client
}

func noRedirect(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }

func NewClient(k *identity.Key, pin string, r config.Route) (*Client, error) {
	if !identity.ValidID(pin) {
		return nil, identity.ErrIdentity
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	t := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if r.Kind == "lan" || r.Kind == "ssh" {
				return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", r.Address)
			}
			token := os.Getenv(r.TokenEnv)
			if len(token) < 32 {
				return nil, fmt.Errorf("环境变量 %s 缺少有效中转令牌", r.TokenEnv)
			}
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if r.Kind == "webapi" {
				return dialHTTP(ctx, r.Address, token)
			}
			// Dial accepts HTTP(S) URLs directly and normalizes the scheme.
			url := strings.TrimRight(r.Address, "/") + "/v1/ws"
			ws, _, e := websocket.Dial(ctx, url, &websocket.DialOptions{
				HTTPClient: &http.Client{CheckRedirect: noRedirect}, HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
			})
			if e != nil {
				return nil, e
			}
			return websocket.NetConn(context.Background(), ws, websocket.MessageBinary), nil
		},
		DisableCompression: true, TLSClientConfig: k.ClientTLS(pin),
		MaxIdleConnsPerHost: 4, MaxConnsPerHost: 12, IdleConnTimeout: 60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second, MaxResponseHeaderBytes: 8192,
	}
	return &Client{r, &http.Client{Transport: t, CheckRedirect: noRedirect}}, nil
}
func (c *Client) Close() { c.client.CloseIdleConnections() }

func (c *Client) Call(ctx context.Context, q p.Request) (p.Response, error) {
	q.Version = p.Version
	payload, err := json.Marshal(q)
	if err != nil || len(payload) > p.MaxRequest {
		return p.Fail(p.Invalid, "请求过大或内容无效"), nil
	}
	// The dialer never performs DNS lookup for this internal virtual host.
	req, err := http.NewRequestWithContext(ctx, "POST", "https://ra-host.invalid/v1/call", bytes.NewReader(payload))
	if err != nil {
		return p.Response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := c.client.Do(req)
	if e != nil {
		return p.Response{}, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return p.Response{}, fmt.Errorf("目标端返回 HTTP %d", resp.StatusCode)
	}
	buf, e := io.ReadAll(io.LimitReader(resp.Body, p.MaxResponse+1))
	if e != nil {
		return p.Response{}, e
	}
	var result p.Response
	if len(buf) > p.MaxResponse || json.Unmarshal(buf, &result) != nil || result.Version != p.Version || q.RequestID != result.RequestID {
		return p.Response{}, errors.New("目标端响应不完整或协议版本不兼容")
	}
	result.Route = c.route.Kind
	return result, nil
}
