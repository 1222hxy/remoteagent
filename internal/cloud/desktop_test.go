package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/controller"
	"remoteagent/internal/credential"
	"remoteagent/internal/identity"

	"remoteagent/internal/store"
)

func TestSharedDeviceLogin(t *testing.T) {
	dir := t.TempDir()
	a := Account{Quick: true, Kind: "mcp", Endpoint: DesktopURL, Name: "pc-01234567", Token: "ra_device_" + strings.Repeat("a", 64)}
	ref, err := credential.Save(dir, a.scope(), a.Token)
	if err != nil {
		t.Fatal(err)
	}
	a.Ref = ref
	file := filepath.Join(dir, "host-quick-mcp.json")
	if err = store.Save(file, a); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadAccount(dir); err != nil || got != a {
		t.Fatal("could not reuse quick MCP login", err)
	}
	a.Name = "another"
	if err = store.Save(file, a); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadAccount(dir); err == nil {
		t.Fatal("accepted renamed device")
	}
}

func TestDesktopRegistration(t *testing.T) {
	dir := t.TempDir()
	m, err := controller.New(dir, "", config.DefaultController(), func() {})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var id string
	if err = json.Unmarshal(m.Handle(ctx, control.Command{Action: "id"}).Data, &id); err != nil {
		t.Fatal(err)
	}
	peer := strings.Repeat("a", 64)
	key := "ra_device_" + strings.Repeat("1", 64)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("X-RA-ID") != id || r.Header.Get("X-RA-Code") != "001234" {
			w.WriteHeader(401)
			return
		}
		_ = json.NewEncoder(w).Encode(grant{Peer: peer, Token: strings.Repeat("b", 64), Address: "192.168.1.2:8942", Server: "https://demo.example/remoteagent", Secondary: strings.Repeat("c", 64)})
	}))
	defer srv.Close()
	for _, alias := range []string{"", "changed"} {
		d := NewDesk(id)
		d.base = srv.URL
		d.client = srv.Client()
		d.account.Token = key
		checked := false
		res := d.join(ctx, dir, alias, "001234", m.Handle, func(check string) { checked = check == checkID(peer, id) })
		if !checked || res.Error != nil || res.Device != "pc-aaaaaaaa" {
			t.Fatal("pairing failed", res.Error)
		}
		var saved config.Device
		if json.Unmarshal(res.Data, &saved) != nil || len(saved.Routes) != 3 || !saved.Routes[0].AutoLAN || saved.Routes[2].Kind != "webapi" {
			t.Fatal("incomplete routes")
		}
		if strings.Contains(string(res.Data), key) || !credential.Saved(saved.Routes[1].TokenEnv) {
			t.Fatal("credential leak")
		}
	}
	if r := m.Handle(ctx, control.Command{Action: "remove", Device: "pc-aaaaaaaa"}); r.Error != nil {
		t.Fatal(r.Error)
	}
}

func TestControllerCancelsBeforeApproval(t *testing.T) {
	dir := t.TempDir()
	m, err := controller.New(dir, "", config.DefaultController(), func() {})
	if err != nil {
		t.Fatal(err)
	}
	peer := strings.Repeat("a", 64)
	self := strings.Repeat("b", 64)
	cancelled := make(chan bool, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/pair/claim":
			_ = json.NewEncoder(w).Encode(grant{Peer: peer})
		case "/v3/pair/cancel":
			cancelled <- r.Header.Get("X-RA-Code") == "001234"
			_, _ = w.Write([]byte("{}"))
		default:
			t.Error("unexpected request", r.URL.Path)
			w.WriteHeader(403)
		}
	}))
	defer srv.Close()
	d := NewDesk(self)
	d.base, d.client = srv.URL, srv.Client()
	d.watch = func(ctx context.Context, check string, poll func(context.Context) error) error {
		if check != checkID(peer, self) {
			t.Fatal("wrong controller check")
		}
		return context.Canceled
	}
	r := d.join(t.Context(), dir, "", "001234", m.Handle, nil)
	if r.Error == nil || len(cancelled) != 1 || !<-cancelled {
		t.Fatal("invitation was not cancelled")
	}
}

func TestHostDeclineCancels(t *testing.T) {
	dir := t.TempDir()
	k, err := identity.LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	grants, err := identity.Open(dir, k)
	if err != nil {
		t.Fatal(err)
	}
	peer := strings.Repeat("f", 64)
	cancelled := make(chan struct{}, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/pair/new":
			_ = json.NewEncoder(w).Encode(grant{Code: "123456"})
		case "/v3/pair/poll":
			_ = json.NewEncoder(w).Encode(grant{Peer: peer, Token: strings.Repeat("b", 64)})
		case "/v3/pair/cancel":
			cancelled <- struct{}{}
			_, _ = w.Write([]byte("{}"))
		default:
			t.Error("unexpected approval")
			w.WriteHeader(403)
		}
	}))
	defer srv.Close()
	d := NewDesk(k.ID)
	d.base = srv.URL
	d.client = srv.Client()
	_, err = d.Host(t.Context(), dir, grants, "", false, Prompt{Account: Account{Name: "host", Token: "test"}, Show: func(string) {}, Confirm: func(context.Context, string) bool { return false }})
	if err == nil || grants.Contains(peer) || len(cancelled) != 1 {
		t.Fatal("denial failed")
	}
}
