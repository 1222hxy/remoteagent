package cli

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/identity"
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
	go func() { ended <- (&Settings{JSON: true}).serveHost(ctx, dir, cfg, &relayOptions{}) }()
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
