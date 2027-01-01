package transport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"remoteagent/internal/config"
	p "remoteagent/internal/protocol"
)

type endpoint struct {
	accepted      func()
	url           string
	headers       http.Header
	host, workers bool
	http          *http.Client
	private       *http.Transport
}

var errWaiting = errors.New("尚无主控接入")
var errNoOffer = errors.New("中转暂无匹配的在线设备或容量不足")
var errCredentials = errors.New("中转拒绝此角色凭据")

func relayError(status int) error {
	switch status {
	case 401, 403:
		return errCredentials
	case 503:
		return errNoOffer
	default:
		return fmt.Errorf("中转返回 HTTP %d", status)
	}
}

func newEndpoint(r config.Route, hostID, controllerID, token string, host bool) (*endpoint, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if r.Relay == "" || r.Address != "" {
		return nil, errors.New("需要单独的中转入口")
	}
	if !p.ValidRelayToken(token) {
		return nil, fmt.Errorf("环境变量 %s 缺少有效中转令牌", r.TokenEnv)
	}
	// The public index selects a room. Only the inner mutual TLS handshake
	// and the host's local authorization grant establish peer identity.
	id := sha256.Sum256([]byte("remoteagent/v2/" + hostID + "/" + controllerID))
	role := "controller"
	if host {
		role = "host"
	}
	ep := &endpoint{
		url:  strings.TrimRight(r.Relay, "/"),
		host: host, workers: r.Kind == "workers",
		headers: make(http.Header),
		http:    &http.Client{CheckRedirect: noRedirect},
	}
	room := hex.EncodeToString(id[:])
	if parts := strings.Split(token, "."); len(parts) == 3 && parts[0] == "ra3" && len(parts[1]) == 64 && len(parts[2]) == 64 {
		room = parts[1]
	}
	ep.headers.Set("X-RA-Pair", room)
	ep.headers.Set("X-RA-Role", role)
	ep.headers.Set("Authorization", "Bearer "+token)
	if ep.workers {
		ep.url += "/v2/ws"
	} else {
		if r.Kind == "ssh" {
			ep.private = sshRelay(r.Relay)
			ep.http.Transport = ep.private
			ep.url = "http://ra-relay.invalid"
		}
		ep.url += "/v2/link"
		ep.http.Timeout = 25 * time.Second
	}
	return ep, nil
}

func (ep *endpoint) closeIdle() {
	if ep != nil && ep.private != nil {
		ep.private.CloseIdleConnections()
	}
}

func (ep *endpoint) connect(ctx context.Context) (net.Conn, error) {
	// A controller can arrive while the listener is still starting, or while
	// a host replaces an offer used by a concurrent probe. Retry only failed
	// dials and explicitly unmatched handshakes, never application data.
	c, err := ep.open(ctx)
	for _, delay := range [...]time.Duration{80 * time.Millisecond, 240 * time.Millisecond, 720 * time.Millisecond} {
		var op *net.OpError
		dialFailed := errors.As(err, &op) && op.Op == "dial"
		if ep.host || !(errors.Is(err, errNoOffer) || dialFailed) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		c, err = ep.open(ctx)
	}
	return c, err
}

func (ep *endpoint) open(ctx context.Context) (net.Conn, error) {
	if !ep.workers {
		return ep.dialHTTP(ctx)
	}
	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	ws, resp, err := websocket.Dial(dial, ep.url, &websocket.DialOptions{HTTPClient: ep.http, HTTPHeader: ep.headers.Clone()})
	cancel()
	if err != nil {
		if resp != nil {
			return nil, relayError(resp.StatusCode)
		}
		return nil, err
	}
	if ep.host {
		if ep.accepted != nil {
			ep.accepted()
		}
		if err := waitForMatch(ctx, ws); err != nil {
			ws.CloseNow()
			return nil, err
		}
		return newWSServerConn(ws), nil
	}
	conn := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	ws.SetReadLimit(64 << 10)
	return conn, nil
}
