package cli

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remoteagent/internal/cloud"
	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
)

// Exercise only the foreground loopback host and its private local control API.
func TestForegroundHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	dir, err := config.Directory(filepath.Join(t.TempDir(), "host"), "host")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultHost()
	cfg.Listen = "127.0.0.1:0"
	ended := make(chan error, 1)
	go func() { ended <- (&Settings{JSON: true}).serveHost(ctx, dir, cfg, &relayOptions{}, nil) }()
	var conn net.Conn
	for {
		if conn, err = control.Connect(ctx, dir); err == nil {
			break
		}
		select {
		case e := <-ended:
			t.Fatalf("host exited early: %v", e)
		case <-ctx.Done():
			t.Fatalf("control not ready: %v", err)
		case <-time.After(30 * time.Millisecond):
		}
	}
	r, err := control.Send(ctx, conn, control.Command{Role: "host", Action: "id"})
	if err != nil || r.Error != nil || len(r.Data) < 2 || !identity.ValidID(string(r.Data[1:len(r.Data)-1])) {
		t.Fatalf("identity: %+v, %v", r, err)
	}
	conn, err = control.Connect(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err = control.Send(ctx, conn, control.Command{Role: "host", Action: "stop"})
	if err != nil || r.Error != nil {
		t.Fatalf("stop: %+v, %v", r, err)
	}
	select {
	case e := <-ended:
		if e != nil {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal("stop timed out")
	}
}

func TestMCPHost(t *testing.T) {
	for _, name := range []string{"outbound-only", "explicit-listen", "with-relay"} {
		t.Run(name, func(t *testing.T) {
			direct := name == "explicit-listen"
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			dir, err := config.Directory(filepath.Join(t.TempDir(), "host"), "host")
			if err != nil {
				t.Fatal(err)
			}
			// Occupy the configured port. The MCP-only host must not try to bind it.
			reserved, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer reserved.Close()
			cfg := config.DefaultHost()
			cfg.Listen = reserved.Addr().String()
			if direct {
				reserved.Close()
			}
			accepted := make(chan *websocket.Conn, 1)
			relayOpen := make(chan struct{}, 1)
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v2/link" {
					if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("r", 32) {
						t.Error("wrong relay credentials")
					}
					select {
					case relayOpen <- struct{}{}:
					default:
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if r.Header.Get("X-RA-Control") != "true" {
					t.Error("MCP host did not advertise control")
				}
				ws, e := websocket.Accept(w, r, nil)
				if e != nil {
					t.Error(e)
					return
				}
				accepted <- ws
			}))
			defer hub.Close()
			t.Setenv(cloud.TokenEnv, strings.Repeat("x", 32))
			client, err := cloud.New(hub.URL, name, os.Getenv(cloud.TokenEnv))
			if err != nil {
				t.Fatal(err)
			}
			relay := &relayOptions{direct: direct}
			if name == "with-relay" {
				t.Setenv("RA_HOST_TOKEN", strings.Repeat("r", 32))
				relay.controller = strings.Repeat("a", 64)
				relay.routes = []config.Route{{Kind: "webapi", Relay: hub.URL, TokenEnv: "RA_HOST_TOKEN"}}
			}
			ended := make(chan error, 1)
			go func() { ended <- (&Settings{JSON: true}).serveHost(ctx, dir, cfg, relay, client) }()
			var ws *websocket.Conn
			select {
			case ws = <-accepted:
				defer ws.CloseNow()
			case err := <-ended:
				t.Fatalf("host exited early: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if _, ok := os.LookupEnv(cloud.TokenEnv); ok {
				t.Fatal("token must be scrubbed before handling calls")
			}
			if name == "with-relay" {
				select {
				case <-relayOpen:
				case <-ctx.Done():
					t.Fatal("MCP blocked the relay")
				}
			}
			if direct {
				conn, err := net.DialTimeout("tcp", cfg.Listen, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				conn.Close()
			}
			id := p.NewID()
			data := []byte(`{"id":"` + id + `","tool":"get_task_status","arguments":{}}`)
			if err := ws.Write(ctx, websocket.MessageText, data); err != nil {
				t.Fatal(err)
			}
			kind, data, err := ws.Read(ctx)
			var reply struct {
				ID     string
				Result json.RawMessage
			}
			if err != nil || kind != websocket.MessageText || json.Unmarshal(data, &reply) != nil || reply.ID != id || len(reply.Result) == 0 {
				t.Fatalf("task listing: %s %v", data, err)
			}
			cancel()
			select {
			case err := <-ended:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("stop timed out")
			}
		})
	}
}
