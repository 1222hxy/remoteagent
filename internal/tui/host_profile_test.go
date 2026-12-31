package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"remoteagent/internal/cloud"
)

func TestAutoConnectSavedMCP(t *testing.T) {
	w := wizard{dir: t.TempDir(), ctx: t.Context()}
	h := HostPlan{Quick: true, Kind: "mcp", Name: "pc-12345678", Endpoint: strings.TrimSuffix(cloud.DefaultMCP, "/mcp"), Token: "ra_device_" + strings.Repeat("a", 64)}
	if _, err := w.saveHost(h); err != nil {
		t.Fatal(err)
	}
	got, err := w.quickMCP()
	if err != nil || got.Name != h.Name || got.Token != h.Token || got.Endpoint != h.Endpoint {
		t.Fatal("unable to restore saved grant", err)
	}
	h.Endpoint = "https://other.example.org"
	if _, err := w.saveHost(h); err != nil {
		t.Fatal(err)
	}
	if _, err := w.quickMCP(); err == nil {
		t.Fatal("unexpected endpoint accepted")
	}
}

func TestSavedMCPKeepsTokenSeparate(t *testing.T) {
	h := HostPlan{Kind: "mcp", Name: "test", Endpoint: "https://example.org", Token: strings.Repeat("secret", 8), Report: func(string, error) {}}
	data, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), h.Token) {
		t.Fatal("saved sensitive fields")
	}
	var restored HostPlan
	if err := json.Unmarshal(data, &restored); err != nil || !restored.valid() || restored.scope() != h.scope() || restored.Token != "" {
		t.Fatal("invalid saved profile")
	}
}

func TestHostPlanValidation(t *testing.T) {
	for _, h := range []HostPlan{
		{Kind: "mcp", Name: "test", Endpoint: "http://example.org"},
		{Kind: "mcp", Name: "bad name", Endpoint: "https://example.org"},
		{Kind: "mcp", Name: "test", Endpoint: "https://example.org", Listen: "127.0.0.1:8942"},
		{Kind: "workers", Endpoint: "http://127.0.0.1:8999"},
		{Kind: "workers", Endpoint: "https://example.org?k=1"},
		{Kind: "workers", Endpoint: "https://example.org", Controller: "invalid"},
		{Kind: "ssh", Endpoint: "ssh://user@example.org"},
		{Kind: "lan", Listen: "0.0.0.0:8942"},
	} {
		if h.valid() {
			t.Errorf("unexpected valid profile %s", h.description())
		}
	}
	for _, h := range []HostPlan{
		{Kind: "workers", Endpoint: "https://example.org", Controller: strings.Repeat("f", 64)},
		{Kind: "webapi", Endpoint: "http://127.0.0.1:8999", Listen: "127.0.0.1:8942"},
		{Kind: "ssh", Endpoint: "ssh://relay"},
		{Kind: "lan", Listen: "127.0.0.1:8942"},
	} {
		if !h.valid() {
			t.Errorf("rejected profile %s", h.description())
		}
	}
}
