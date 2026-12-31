package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

type updateTransport func(*http.Request) (*http.Response, error)

func (f updateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUpdateDomainAndRedirect(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	redirect := false
	http.DefaultTransport = updateTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://ra.cocoseek.xyz/dl/updates/latest" {
			t.Fatalf("unexpected URL %s", r.URL)
		}
		resp := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"tag_name":"v9.1.0","body":"Notes"}`))}
		if redirect {
			resp.StatusCode = 302
			resp.Header.Set("Location", "https://github.com/")
		}
		return resp, nil
	})
	result, err := updateClient(t.Context(), false, nil)
	if err != nil || result["available"] != true || result["changelog"] != "Notes" {
		t.Fatal(result, err)
	}
	redirect = true
	if _, err = updateClient(t.Context(), false, nil); err == nil {
		t.Fatal("redirect accepted")
	}
}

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
