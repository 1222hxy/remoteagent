package integration

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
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
	until, _ := ctx.Deadline()
	engine, e := host.NewShare(hk, grants, session.Defaults(), ck.ID, until)
	if e != nil {
		t.Fatal(e)
	}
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
	// A previously paired device cannot join a different operator's share.
	other, e := identity.LoadOrCreate(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = grants.Set(other.ID, true); e != nil {
		t.Fatal(e)
	}
	uninvited, e := transport.NewClient(other, hk.ID, a)
	if e != nil {
		t.Fatal(e)
	}
	defer uninvited.Close()
	if res, err := uninvited.Call(ctx, p.Request{Op: "list"}); err == nil && res.Error == nil {
		t.Fatal("uninvited peer admitted")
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
	hostToken, access := p.NewID(), p.NewID()
	handler, e := relay.NewPairs(access, hostToken)
	if e != nil {
		t.Fatal(e)
	}
	var joins atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-RA-Role") == "controller" && r.Header.Get("X-RA-Action") == "open" {
			// Reproduce a controller arriving just before the waiting host.
			if joins.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer api.Close()
	defer handler.Close()
	t.Setenv("RA_TEST_API", access)
	t.Setenv("RA_TEST_HOST", hostToken)
	offer := config.Route{Kind: "webapi", Relay: api.URL, TokenEnv: "RA_TEST_HOST"}
	meeting, e := transport.Meet(ctx, hk.ID, ck.ID, []config.Route{offer}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer meeting.Close()
	go engine.Serve(ctx, meeting)
	route := config.Route{Kind: "webapi", Address: a.Address, Relay: api.URL, TokenEnv: "RA_TEST_API"}
	device := config.Device{Name: "test", Pin: hk.ID, Mode: "webapi", Routes: []config.Route{route}}
	r, e := routing.New(config.DefaultController(), device, ck)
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
	if result.Route != "webapi" || result.Mode != "direct" || joins.Load() != 0 || result.State != "running" {
		t.Fatalf("start: %+v", result)
	}
	id := result.TaskID
	send := p.Request{Op: "input", ID: id, Input: []byte("hello"), Seq: 1}
	call(send)
	cancelLAN()
	<-stopped
	// Query after losing the original acknowledgement, then check de-duplication.
	receipt := call(p.Request{Op: "lookup", RequestID: start.RequestID})
	if receipt.Route != "webapi" || receipt.Mode != "relay" || receipt.TaskID != id || call(start).TaskID != id {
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
	if joins.Load() != 2 {
		t.Fatal("expected one unmatched handshake and a single reused relay connection")
	}
	// A role rejection happens before the application can receive input.
	wrongRole, e := transport.NewClient(ck, hk.ID, offer)
	if e != nil {
		t.Fatal(e)
	}
	defer wrongRole.Close()
	if _, e = wrongRole.Call(ctx, send); !errors.Is(e, transport.ErrNotSent) {
		t.Fatalf("relay rejection was mistaken for a possible send: %v", e)
	}
	restored, e := net.Listen("tcp", a.Address)
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	go engine.Serve(ctx, restored)
	if probe := r.Heartbeat(ctx); probe.Error != nil || probe.Mode != "direct" || call(p.Request{Op: "status", ID: id}).Mode != "direct" {
		t.Fatal("did not return to the restored direct path")
	}
	if e := engine.Revoke(ck.ID); e != nil {
		t.Fatal(e)
	}
	// Even a newly granted identity cannot resume a revoked share.
	if e = grants.Set(ck.ID, true); e != nil {
		t.Fatal(e)
	}
	if v := r.Call(ctx, p.Request{Op: "status", ID: id}); v.Error == nil {
		t.Fatal("revoked peer reconnected")
	}
}
