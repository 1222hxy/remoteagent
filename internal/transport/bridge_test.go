package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
)

func TestBridgeReuseAndCleanup(t *testing.T) {
	host, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	caller, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	token := p.NewID()
	t.Setenv("RA_TEST", token)
	for _, kind := range []string{"workers", "webapi"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			bridge, err := NewBridge(token)
			if err != nil {
				t.Fatal(err)
			}
			origin := httptest.NewServer(bridge)
			defer origin.Close()
			var opens atomic.Int32
			closed := make(chan struct{}, 1)
			srv := &http.Server{
				ConnState: func(_ net.Conn, state http.ConnState) {
					if state == http.StateNew {
						opens.Add(1)
					} else if state == http.StateClosed {
						select {
						case closed <- struct{}{}:
						default:
						}
					}
				},
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var q p.Request
					if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
						t.Error(err)
						return
					}
					resp := p.OK(q.Input)
					resp.RequestID = q.RequestID
					json.NewEncoder(w).Encode(resp)
				}),
			}
			go srv.Serve(tls.NewListener(bridge, host.ServerTLS()))
			defer srv.Close()
			client, err := NewClient(caller, host.ID, config.Route{Kind: kind, Address: strings.ToUpper(origin.URL), TokenEnv: "RA_TEST"})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			for i := range 3 {
				// Vary binary data across requests and span multiple TLS records.
				q := p.Request{Op: "probe", RequestID: p.NewID(), Input: bytes.Repeat([]byte{0, byte(i), 255, 42}, 15000)}
				res, err := client.Call(ctx, q)
				if err != nil || !bytes.Equal(res.Data, p.OK(q.Input).Data) {
					t.Fatalf("call %d did not round-trip: %v", i, err)
				}
			}
			client.Close()
			select {
			case <-closed:
				if opens.Load() != 1 || len(bridge.slots) != 0 {
					t.Fatal("connection was not reused or not released")
				}
			case <-ctx.Done():
				t.Fatal("connection did not close")
			}
		})
	}
}
