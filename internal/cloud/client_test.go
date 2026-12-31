package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/version"
)

const fakeToken = "development-only-token-00000000000"

func TestClientConfig(t *testing.T) {
	for _, v := range []struct{ url, name, token string }{
		{"", "a", fakeToken}, {"https://a", "", fakeToken}, {"https://a", ".name", fakeToken},
		{"https://a", "name", "short"}, {"https://a", strings.Repeat("n", 64), fakeToken},
		{"http://example.org", "a", fakeToken}, {"https://a/path", "a", fakeToken},
		{"https://user:pw@a", "a", fakeToken}, {"https://a?b", "a", fakeToken},
	} {
		if _, err := New(v.url, v.name, v.token); err == nil {
			t.Errorf("accepted %s %q", v.url, v.name)
		}
	}
	for _, s := range []string{"https://example.org", "http://[::1]:8855/"} {
		if _, err := New(s, "Linux.pc_0-1", fakeToken); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRejectRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/device" {
			t.Error("followed redirect")
			return
		}
		http.Redirect(w, r, "/unexpected", http.StatusFound)
	}))
	defer server.Close()
	c, err := New(server.URL, "pc", fakeToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.dial(t.Context()); err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("expected redirect rejection: %v", err)
	}
}

func TestLatencyWithinClockTick(t *testing.T) {
	var c Client
	if c.Latency() != 0 {
		t.Fatal("unexpected sample before first pong")
	}
	c.recordLatency(0)
	if c.Latency() != time.Nanosecond {
		t.Fatal("a successful ping must be distinguishable from no sample")
	}
	c.recordLatency(12 * time.Millisecond)
	if c.Latency() != 12*time.Millisecond {
		t.Fatal("measured duration changed")
	}
}

func TestRetryAndBoundCalls(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	accepted := make(chan *websocket.Conn, 1)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusConflict)
			return
		}
		for key, want := range map[string]string{
			"Authorization": "Bearer " + fakeToken, "X-RA-Name": "box",
			"X-RA-OS": runtime.GOOS, "X-RA-Arch": runtime.GOARCH,
			"X-RA-Version": version.Current, "X-RA-Control": "true",
		} {
			if r.Header.Get(key) != want {
				t.Errorf("wrong %s", key)
			}
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		accepted <- ws
	}))
	defer server.Close()
	c, err := New(server.URL+"/", "box", fakeToken)
	if err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	done := make(chan struct{})
	events := make(chan error, 8)
	go func() {
		defer close(done)
		c.Run(ctx, func(ctx context.Context, data []byte) []byte {
			select {
			case <-block:
			case <-ctx.Done():
			}
			return data
		}, func(err error) { events <- err })
	}()
	var ws *websocket.Conn
	select {
	case ws = <-accepted:
		defer ws.CloseNow()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if e := <-events; e == nil || !strings.Contains(e.Error(), "409") {
		t.Fatalf("conflict: %v", e)
	}
	if e := <-events; e != nil {
		t.Fatalf("online: %v", e)
	}
	var last string
	for i := 0; i <= maxCalls; i++ {
		last = p.NewID()
		if err := ws.Write(ctx, websocket.MessageText, []byte(`{"id":"`+last+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	kind, data, err := ws.Read(ctx)
	var result struct {
		ID    string
		Error *p.Fault
	}
	if err != nil || kind != websocket.MessageText || json.Unmarshal(data, &result) != nil ||
		result.ID != last || result.Error == nil || result.Error.Code != p.Busy {
		t.Fatalf("busy: %s %v", data, err)
	}
	close(block)
	for range maxCalls {
		if _, _, err := ws.Read(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// Reading on the server also handles the client's WebSocket ping.
	ws.CloseRead(ctx)
	deadline := time.Now().Add(2 * time.Second)
	for c.Latency() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if c.Latency() <= 0 {
		t.Fatal("missing WebSocket latency sample")
	}
	cancel()
	select {
	case <-done:
		if c.Latency() != 0 {
			t.Fatal("stale latency after disconnect")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("client did not stop")
	}
}
