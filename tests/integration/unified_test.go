//go:build smoke

package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
)

// Exercise both roles from an isolated copy with no sibling binaries.
func TestUnifiedCLI(t *testing.T) {
	bin := os.Getenv("RA_BIN_DIR")
	if bin == "" {
		bin = filepath.Join("..", "..", "bin")
	}
	file := "remoteagent"
	if runtime.GOOS == "windows" {
		file = "RemoteAgent.exe"
	}
	src, err := os.ReadFile(filepath.Join(bin, file))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, file)
	if err = os.WriteFile(exe, src, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "controller.json")
	if err = os.WriteFile(cfg, []byte(`{"discovery":{"enabled":false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := func(args ...string) *exec.Cmd {
		flags := []string{"--home", filepath.Join(dir, "state"), "--json"}
		if args[0] != "host" {
			flags = append(flags, "--config", cfg)
		}
		return exec.CommandContext(ctx, exe, append(flags, args...)...)
	}
	server := cmd("host", "serve", "--listen", "127.0.0.1:0")
	boot, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd("manager", "stop").Run()
		_ = cmd("host", "stop").Run()
		if e := server.Wait(); e != nil {
			t.Error(e)
		}
	}()
	var startup struct{ Data struct{ Listen string } }
	if err = json.NewDecoder(boot).Decode(&startup); err != nil || startup.Data.Listen == "" {
		t.Fatal("host did not start", err)
	}
	run := func(input string, args ...string) p.Response {
		t.Helper()
		c := cmd(args...)
		c.Stdin = strings.NewReader(input)
		raw, e := c.Output()
		var r p.Response
		if e != nil || json.Unmarshal(raw, &r) != nil || r.Error != nil {
			t.Fatalf("%s failed: %v %v", args[0], e, r.Error)
		}
		return r
	}
	var code string
	if err = json.Unmarshal(run("", "host", "pair-code").Data, &code); err != nil {
		t.Fatal(err)
	}
	run(code, "device", "pair", "local", "--address", startup.Data.Listen)
	result := run("", "task", "run", "local", "--", "hostname")
	if result.Status == nil || result.ExitCode == nil || *result.ExitCode != 0 || len(result.Chunks) == 0 {
		t.Fatal("missing task output")
	}
}
