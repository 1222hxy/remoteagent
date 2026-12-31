package localipc

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestSecureDirKeepsParentPermissions(t *testing.T) {
	parent := t.TempDir()
	if err := os.Chmod(parent, 0755); err != nil {
		t.Fatal(err)
	}
	if err := SecureDir(filepath.Join(parent, "private")); err != nil {
		t.Fatal(err)
	}
	// The parent retains its ordinary inherited ACL on Windows or 0755 on Linux.
	if err := SecureDir(parent); err == nil {
		t.Fatal("accepted or changed a non-private directory")
	}
}

func TestExclusiveListenerAndHTTPReuse(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app", "private")
	for range 2 {
		if err := SecureDir(dir); err != nil {
			t.Fatal(err)
		}
	}
	l, err := Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if duplicate, err := Listen(dir); err == nil {
		duplicate.Close()
		t.Fatal("second listener acquired the same endpoint")
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})}
	go server.Serve(l)
	defer server.Close()
	var dials atomic.Int32
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		dials.Add(1)
		return Dial(ctx, dir)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	for range 2 {
		resp, err := client.Get("http://local/")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatal(resp.Status)
		}
	}
	if dials.Load() != 1 {
		t.Fatal("HTTP did not reuse the connection")
	}
}
