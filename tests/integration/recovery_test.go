package integration

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/host"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/relay"
	"remoteagent/internal/routing"
	"remoteagent/internal/session"
	"remoteagent/internal/transport"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--echo-input" {
		io.Copy(os.Stdout, os.Stdin)
		os.Exit(7)
	}
	os.Exit(m.Run())
}

// All servers use isolated loopback listeners. No public services or keys.
func TestPairedTaskSurvivesRouteChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	hk, e := identity.LoadOrCreate(dir)
	if e != nil {
		t.Fatal(e)
	}
	ck, e := identity.LoadOrCreate(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	grants, e := identity.Open(dir, hk)
	if e != nil {
		t.Fatal(e)
	}
	engine := host.New(hk, grants, session.Defaults())
	defer engine.Close()
	direct, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	lan, cancelLAN := context.WithCancel(ctx)
	defer cancelLAN()
	stopped := make(chan struct{})
	go func() { _ = engine.Serve(lan, direct); close(stopped) }()
	a := config.Route{Kind: "lan", Address: direct.Addr().String()}
	plain, e := transport.NewClient(ck, hk.ID, a)
	if e != nil {
		t.Fatal(e)
	}
	defer plain.Close()
	check := func(res p.Response, err error) p.Response {
		t.Helper()
		if err != nil || res.Error != nil {
			t.Fatalf("call failed: %v, %v", err, res.Error)
		}
		return res
	}
	denied, e := plain.Call(ctx, p.Request{Op: "list"})
	if e != nil || denied.Error == nil || denied.Error.Code != p.Denied {
		t.Fatalf("unpaired access: %v %v", denied, e)
	}
	code, e := grants.Issue()
	if e != nil {
		t.Fatal(e)
	}
	_, secret, _ := identity.ParseCode(code)
	check(plain.Call(ctx, p.Request{Op: "pair", Code: secret}))
	const internal = "test-only-origin-token-000000000000000"
	const access = "test-only-relay-token-0000000000000000"
	bridge, e := transport.NewBridge(internal)
	if e != nil {
		t.Fatal(e)
	}
	go engine.Serve(ctx, bridge)
	origin := httptest.NewServer(bridge)
	defer origin.Close()
	defer bridge.Close()
	handler, e := relay.New(origin.URL, access, internal)
	if e != nil {
		t.Fatal(e)
	}
	api := httptest.NewServer(handler)
	defer api.Close()
	t.Setenv("RA_TEST_API", access)
	b := config.Route{Kind: "webapi", Address: api.URL, TokenEnv: "RA_TEST_API"}
	cfg := config.DefaultController()
	r, e := routing.New(cfg, config.Device{Name: "test", Pin: hk.ID, Routes: []config.Route{a, b}}, ck)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	call := func(q p.Request) p.Response {
		t.Helper()
		if q.RequestID == "" {
			q.RequestID = p.NewID()
		}
		return check(r.Call(ctx, q), nil)
	}
	start := p.Request{Op: "start", RequestID: p.NewID(), Args: []string{os.Args[0], "--echo-input"}}
	result := call(start)
	if result.Route != "lan" || result.State != "running" {
		t.Fatalf("start: %+v", result)
	}
	id := result.TaskID
	send := p.Request{Op: "input", ID: id, Input: []byte("hello"), Seq: 1}
	call(send)
	cancelLAN()
	<-stopped
	// Query after losing the original acknowledgement, then check de-duplication.
	receipt := call(p.Request{Op: "lookup", RequestID: start.RequestID})
	if receipt.Route != "webapi" || receipt.TaskID != id || call(start).TaskID != id {
		t.Fatal("wrong receipt or duplicate task")
	}
	send.RequestID = p.NewID()
	if out := r.Call(ctx, send); out.Error == nil || out.Error.Code != p.Conflict {
		t.Fatal("replayed input accepted")
	}
	call(p.Request{Op: "eof", ID: id, Seq: 2})
	var off int64
	var out strings.Builder
	for {
		res := call(p.Request{Op: "read", ID: id, Offset: off, WaitMS: 500})
		for _, chunk := range res.Chunks {
			out.Write(chunk.Data)
		}
		off = res.NextOffset
		if res.Done() {
			if res.ExitCode == nil || *res.ExitCode != 7 || out.String() != "hello" {
				t.Fatalf("exit or output: %+v %q", res.Status, out.String())
			}
			break
		}
	}
	// Exercise the WebSocket origin with the same engine and a real TLS handshake.
	t.Setenv("RA_TEST_WS", internal)
	ws, e := transport.NewClient(ck, hk.ID, config.Route{Kind: "workers", Address: origin.URL, TokenEnv: "RA_TEST_WS"})
	if e != nil {
		t.Fatal(e)
	}
	defer ws.Close()
	check(ws.Call(ctx, p.Request{Op: "status", ID: id}))
	if e := engine.Revoke(ck.ID); e != nil {
		t.Fatal(e)
	}
	if v, e := ws.Call(ctx, p.Request{Op: "status", ID: id}); e == nil && v.Error == nil {
		t.Fatal("revoked peer still authorized")
	}
	// A request with a newly opened connection must also fail.
	if v := r.Call(ctx, p.Request{Op: "status", ID: id}); v.Error == nil {
		t.Fatal("revoked peer reconnected")
	}
}

var _ http.Handler = (*transport.Bridge)(nil)
