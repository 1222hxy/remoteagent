package localipc

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestStaleSocketAndFileSafety(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	if err := SecureDir(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "control.sock")
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	stale.Close()
	l, err := Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := Listen(dir); err == nil {
		duplicate.Close()
		t.Fatal("replaced regular file")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("file was not preserved")
	}
}
