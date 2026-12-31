package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChangeRequiresPreview(t *testing.T) {
	for _, r := range []Request{
		{Name: "power", Action: "reboot"},
		{Name: "software", Action: "uninstall", Args: []string{"example"}},
		{Name: "process", Action: "kill", Args: []string{"2147483647", "123"}},
		{Name: "disk", Action: "clean"},
	} {
		_, err := Run(t.Context(), r)
		if !errors.Is(err, ErrConfirmationRequired) || !strings.Contains(err.Error(), "--confirm") {
			t.Errorf("%s: expected preview, got %v", r.Name, err)
		}
	}
}

func TestInvalidTargetsRejectedBeforeConfirmation(t *testing.T) {
	for _, r := range []Request{
		{Name: "disk", Action: "clean", Args: []string{".."}},
		{Name: "software", Action: "install", Args: []string{"--all"}},
		{Name: "process", Action: "kill", Args: []string{"1", "123"}},
		{Name: "network", Action: "ping", Args: []string{"192.0.2.0/24"}},
	} {
		if _, err := Run(t.Context(), r); err == nil || errors.Is(err, ErrConfirmationRequired) {
			t.Errorf("unexpected validation for %s: %v", r.Name, err)
		}
	}
}

func TestLargeFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture")
	if err := os.WriteFile(path, make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "small"), []byte("small"), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := Run(t.Context(), Request{Name: "disk", Action: "large", Args: []string{dir, "1"}})
	if err != nil {
		t.Fatal(err)
	}
	result := value.(scan)
	if len(result.Files) != 1 || result.Files[0].Path != path || result.Partial {
		t.Fatalf("unexpected scan: %+v", result)
	}
}

func TestCacheScope(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "remoteagent", "tmp")
	if err := os.MkdirAll(tmp, 0700); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-48 * time.Hour)
	for _, name := range []string{"ra-old.tmp", "ra-new.tmp", "other.tmp"} {
		path := filepath.Join(tmp, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if name != "ra-new.tmp" {
			if err := os.Chtimes(path, stale, stale); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := cleanCache(t.Context(), dir, Request{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	remaining, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 2 || remaining[0].Name() != "other.tmp" || remaining[1].Name() != "ra-new.tmp" {
		t.Fatalf("unexpected files: %v", remaining)
	}
}
