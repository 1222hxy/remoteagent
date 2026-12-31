package credential

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestScopedCredential(t *testing.T) {
	dir := t.TempDir()
	token := strings.Repeat("secret", 8)
	scope := Scope("controller", "workers", "https://example.org", "peer")
	ref, err := Save(dir, scope, token)
	if err != nil {
		t.Fatal(err)
	}
	if !Saved(ref) || Saved(ref+"/a") || strings.Contains(ref, token) {
		t.Fatal("invalid credential reference")
	}
	path := filepath.Join(dir, ref+".secret")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && bytes.Contains(data, []byte(token)) {
		t.Fatal("token stored unencrypted")
	}
	if runtime.GOOS == "linux" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("insecure file permissions")
		}
	}
	if Load(dir, scope, ref) != token {
		t.Fatal("cannot load saved token")
	}
	for _, wrong := range []string{
		Scope("host", "workers", "https://example.org", "peer"),
		Scope("controller", "webapi", "https://example.org", "peer"),
		Scope("controller", "workers", "https://other.example.org", "peer"),
		Scope("controller", "workers", "https://example.org", "other"),
	} {
		if Load(dir, wrong, ref) != "" {
			t.Fatal("credential used outside original scope")
		}
	}
	t.Setenv(ref, token)
	if err := Remove(dir, ref); err != nil || Load(dir, scope, ref) != "" {
		t.Fatal("removed reference must not fall back to environment")
	}
	t.Setenv("RA_TEST_TOKEN", token)
	if Load(dir, scope, "RA_TEST_TOKEN") != token {
		t.Fatal("environment compatibility")
	}
	if _, err := Save(dir, scope, "invalid"); err == nil {
		t.Fatal("invalid token accepted")
	}
}
