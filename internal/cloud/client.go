// Package cloud connects a host to the Worker's MCP device hub. Unlike a
// relay, this channel carries bounded tool calls, never a controller stream.
package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/shirou/gopsutil/v4/host"

	"remoteagent/internal/config"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/version"
)

const (
	TokenEnv   = "RA_MCP_HOST_TOKEN"
	maxMessage = 128 << 10
	maxCalls   = 4
)

type Client struct {
	url    string
	header http.Header
	rtt    atomic.Int64
}

// Latency is the last successful WebSocket ping round trip. Zero means
// disconnected or awaiting the first pong on a new socket.
func (c *Client) Latency() time.Duration { return time.Duration(c.rtt.Load()) }

func (c *Client) recordLatency(elapsed time.Duration) {
	// A local pong may arrive within the same clock tick. Reserve zero
	// for disconnected sockets and connections that have no sample yet.
	c.rtt.Store(int64(max(time.Nanosecond, elapsed)))
}

func New(base, name, token string) (*Client, error) {
	if base == "" || !config.ValidName(name) {
		return nil, errors.New("请同时指定 --mcp HTTPS 入口和 --name 设备别名（1 到 63 个字母、数字、点、下划线或短横线，以字母或数字开头）")
	}
	if err := config.ValidateRelayURL(base, true); err != nil {
		return nil, fmt.Errorf("--mcp: %w", err)
	}
	if !p.ValidRelayToken(token) {
		return nil, fmt.Errorf("请设置 %s，需要 32 到 4096 字节的有效 Bearer 令牌", TokenEnv)
	}
	h := make(http.Header)
	h.Set("Authorization", "Bearer "+token)
	h.Set("X-RA-Name", name)
	h.Set("X-RA-OS", runtime.GOOS)
	if platform, _, release, err := host.PlatformInformation(); err == nil {
		label := strings.TrimSpace(strings.TrimPrefix(platform, "Microsoft ") + " " + release)
		if len(label) <= 128 && strings.IndexFunc(label, func(r rune) bool { return r < 32 || r > 126 }) == -1 {
			h.Set("X-RA-Platform", label)
		}
	}
	h.Set("X-RA-Arch", runtime.GOARCH)
	h.Set("X-RA-Version", version.Current)
	h.Set("X-RA-Control", "true")
	return &Client{url: strings.TrimSuffix(base, "/") + "/v2/device", header: h}, nil
}

func (c *Client) Name() string { return c.header.Get("X-RA-Name") }

func (c *Client) Control() bool { return c.header.Get("X-RA-Control") == "true" }

type Handler func(context.Context, []byte) []byte

// Run reconnects until cancellation. No requests are retried across sockets.
// report receives nil when the device goes online.
func (c *Client) Run(ctx context.Context, handle Handler, report func(error)) {
	delay := time.Second
	for ctx.Err() == nil {
		ws, err := c.dial(ctx)
		if err == nil {
			report(nil)
			delay = time.Second
			err = c.serve(ctx, ws, handle)
			c.rtt.Store(0)
		}
		if ctx.Err() != nil {
			return
		}
		report(err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
			delay = min(delay*2, 30*time.Second)
		}
	}
}

func (c *Client) dial(parent context.Context) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	ws, res, err := websocket.Dial(ctx, c.url, &websocket.DialOptions{
		HTTPHeader: c.header,
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	})
	if err != nil && res != nil {
		switch res.StatusCode {
		case http.StatusConflict:
			return nil, fmt.Errorf("设备名称 %q 已在线，请检查 --name (HTTP 409)", c.Name())
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, fmt.Errorf("入口拒绝连接，请检查 %s (HTTP %d)", TokenEnv, res.StatusCode)
		default:
			return nil, fmt.Errorf("设备握手失败 (HTTP %d)", res.StatusCode)
		}
	}
	return ws, err
}

func (c *Client) serve(parent context.Context, ws *websocket.Conn, handle Handler) error {
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		ws.CloseNow()
		wg.Wait()
	}()
	ws.SetReadLimit(maxMessage)
	wg.Go(func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			ping, stop := context.WithTimeout(ctx, 10*time.Second)
			start := time.Now()
			err := ws.Ping(ping)
			stop()
			if err != nil {
				cancel()
				return
			}
			c.recordLatency(time.Since(start))
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	send := func(data []byte) {
		write, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		if ws.Write(write, websocket.MessageText, data) != nil {
			cancel()
		}
	}
	slots := make(chan struct{}, maxCalls)
	for {
		kind, data, err := ws.Read(ctx)
		if err != nil {
			return err
		}
		if kind != websocket.MessageText {
			return errors.New("MCP 设备连接只接受 JSON 文本")
		}
		select {
		case slots <- struct{}{}:
			wg.Go(func() {
				defer func() { <-slots }()
				call, stop := context.WithTimeout(ctx, 20*time.Second)
				defer stop()
				result := handle(call, data)
				if ctx.Err() == nil {
					send(result)
				}
			})
		default:
			var reply struct {
				ID    string  `json:"id"`
				Error p.Fault `json:"error"`
			}
			if json.Unmarshal(data, &reply) == nil && p.ValidID(reply.ID) {
				reply.Error = p.Fault{Code: p.Busy, Message: "设备正在处理其他请求，请稍后重试"}
				out, _ := json.Marshal(reply)
				send(out)
			}
		}
	}
}
