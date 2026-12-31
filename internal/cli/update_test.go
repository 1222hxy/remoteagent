package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
)

func TestUpdatePackage(t *testing.T) {
	for _, tag := range []string{"1.2.0-beta", "../v1.0.1", "v2.5", "v01.2.0", "v1.2.3/"} {
		if _, err := stable(tag); err == nil {
			t.Fatal(tag)
		}
	}
	if v, err := stable("v1.20.30"); err != nil || v != [3]int{1, 20, 30} {
		t.Fatal(v, err)
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("missing go build info")
	}
	src, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.CreateHeader(&zip.FileHeader{Name: "demo", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write(bin); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "client")
	if err = os.WriteFile(dest, []byte("old"), 0700); err != nil {
		t.Fatal(err)
	}
	if installArchive(t.Context(), buf.Bytes(), dest, "demo", "other") == nil {
		t.Fatal("wrong program accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if installArchive(ctx, buf.Bytes(), dest, "demo", info.Path) == nil {
		t.Fatal("installed after cancellation")
	}
	if b, _ := os.ReadFile(dest); string(b) != "old" {
		t.Fatal("old executable changed")
	}
	if err = installArchive(t.Context(), buf.Bytes(), dest, "demo", info.Path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); !bytes.Equal(bin, b) {
		t.Fatal("bad installation")
	}
}
