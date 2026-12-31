package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyMCPConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "host.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"listen":"127.0.0.1:2222","mcp_tasks":{"old":{"args":["hostname"]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := LoadHost(dir, "")
	if err != nil || h.Listen != "127.0.0.1:2222" {
		t.Fatalf("legacy configuration: %+v %v", h, err)
	}
	b, err := json.Marshal(h)
	if err != nil || strings.Contains(string(b), "mcp_tasks") {
		t.Fatal("legacy tasks retained")
	}
}
