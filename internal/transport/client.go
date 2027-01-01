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
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/credential"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
)

type Client struct {
	lan    *atomic.Pointer[string]
	route  config.Route
	client *http.Client
	ep     *endpoint
}

func noRedirect(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }

// ErrNotSent is only returned if the HTTP transport never obtained a
// connection on which it could have submitted this request.
var ErrNotSent = errors.New("尚未建立连接，请求未发送")

func NewClient(k *identity.Key, pin string, r config.Route) (*Client, error) {
	return NewClientIn("", k, pin, r)
}

func NewClientIn(dir string, k *identity.Key, pin string, r config.Route) (*Client, error) {
	if !identity.ValidID(pin) {
		return nil, identity.ErrIdentity
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if len(r.Legs()) != 1 {
		return nil, errors.New("请为每条实际线路单独建立客户端")
	}
	var ep *endpoint
	var setup error
	if r.Relay != "" {
		token := credential.Load(dir, credential.Scope("controller", r.Kind, r.Relay, pin), r.TokenEnv)
		ep, setup = newEndpoint(r, pin, k.ID, token, false)
	}
	var lan atomic.Pointer[string]
	lan.Store(&r.Address)
	t := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if setup != nil {
				return nil, setup
			}
			if ep != nil {
				// Keep the relay's HTTP trace separate. A connection to the
				// relay does not mean we could have sent a request to ra-host.
				dial, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				stop := context.AfterFunc(ctx, cancel)
				defer stop()
				defer cancel()
				return ep.connect(dial)
			}
			if r.Kind == "ssh" {
				return sshService(ctx, r.Address, false)
			}
			if r.AutoLAN {
				address := *lan.Load()
				if !onLAN(address) {
					return nil, errors.New("未发现同网段地址 / No shared LAN")
				}
				return (&net.Dialer{Timeout: 850 * time.Millisecond}).DialContext(ctx, "tcp", address)
			}
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", r.Address)
		},
		DisableCompression: true, TLSClientConfig: k.ClientTLS(pin),
		MaxIdleConnsPerHost: 4, MaxConnsPerHost: 12, IdleConnTimeout: 60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second, MaxResponseHeaderBytes: 8192,
	}
	return &Client{lan: &lan, route: r, client: &http.Client{Transport: t, CheckRedirect: noRedirect}, ep: ep}, nil
}
func (c *Client) Close() { c.client.CloseIdleConnections(); c.ep.closeIdle() }

func onLAN(address string) bool {
	if !config.PrivateAddress(address) {
		return false
	}
	host, _, _ := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if network, ok := a.(*net.IPNet); ok && network.IP.IsPrivate() && network.Contains(ip) {
			return true
		}
	}
	return false
}

func (c *Client) LAN() (string, bool) { return *c.lan.Load(), c.route.AutoLAN }
func (c *Client) UpdateLAN(address string) {
	if c.route.AutoLAN && config.PrivateAddress(address) && *c.lan.Swap(&address) != address {
		c.client.CloseIdleConnections()
	}
}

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
	var connected atomic.Bool
	if q.Mutating() {
		trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
		req = req.WithContext(httptrace.WithClientTrace(ctx, trace))
	}
	resp, e := c.client.Do(req)
	if e != nil {
		if q.Mutating() && !connected.Load() {
			return p.Response{}, errors.Join(ErrNotSent, e)
		}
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
	result.Mode = "direct"
	if c.route.Relay != "" {
		result.Mode = "relay"
	}
	return result, nil
}
