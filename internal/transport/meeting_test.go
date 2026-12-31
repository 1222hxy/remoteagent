package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"remoteagent/internal/config"
)

func TestWorkersOfferStatus(t *testing.T) {
	token := strings.Repeat("test", 10)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/ws" || r.Header.Get("X-RA-Role") != "host" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		if err = ws.Write(ctx, websocket.MessageText, []byte("ready")); err != nil {
			t.Error(err)
			return
		}
		<-ctx.Done()
	}))
	defer srv.Close()
	r := config.Route{Kind: "workers", Relay: srv.URL, TokenEnv: "RA_TEST"}
	ep, err := newEndpoint(r, strings.Repeat("a", 64), strings.Repeat("b", 64), token, true)
	if err != nil {
		t.Fatal(err)
	}
	ep.http.Transport = srv.Client().Transport
	accepted := false
	ep.accepted = func() { accepted = true }
	conn, err := ep.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if !accepted {
		t.Fatal("missing offer status")
	}
	ep.headers.Del("Authorization")
	accepted = false
	if _, err := ep.connect(ctx); !Rejected(err) || accepted {
		t.Fatal("expected rejection")
	}
}
