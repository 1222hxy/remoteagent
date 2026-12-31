//go:build smoke

package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
)

// TestCLI uses the packaged binaries. It never publishes a service on the LAN.
func TestCLI(t *testing.T) {
	bin := os.Getenv("RA_BIN_DIR")
	if bin == "" {
		bin = filepath.Join("..", "..", "bin")
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "controller.json")
	if e := os.WriteFile(cfg, []byte(`{"discovery":{"enabled":false}}`), 0600); e != nil {
		t.Fatal(e)
	}
	command := func(name string, args ...string) *exec.Cmd {
		flags := []string{"--home", filepath.Join(dir, name), "--json"}
		if name == "ractl" {
			flags = append(flags, "--config", cfg)
		}
		return exec.CommandContext(ctx, filepath.Join(bin, name+ext), append(flags, args...)...)
	}
	host := command("ra-host", "serve", "--listen", "127.0.0.1:0")
	out, err := host.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	host.Stderr = os.Stderr
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = command("ractl", "manager", "stop").Run()
		_ = command("ra-host", "stop").Run()
		if err := host.Wait(); err != nil {
			t.Errorf("host stop: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}()
	var boot struct{ Data struct{ Listen string } }
	if err := json.NewDecoder(bufio.NewReader(out)).Decode(&boot); err != nil {
		t.Fatal(err)
	}
	run := func(name, input string, args ...string) p.Response {
		t.Helper()
		cmd := command(name, args...)
		cmd.Stdin = strings.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		data, e := cmd.Output()
		var r p.Response
		if json.Unmarshal(data, &r) != nil || e != nil || r.Error != nil {
			t.Fatalf("%s %s: %v %v %s", name, args[0], e, r.Error, stderr.String())
		}
		return r
	}
	field := func(r p.Response) string {
		var v string
		if e := json.Unmarshal(r.Data, &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	ctl := func(args ...string) p.Response { t.Helper(); return run("ractl", "", args...) }
	token := field(run("ra-host", "", "pair-code"))
	run("ractl", token, "device", "pair", "local", "--address", boot.Data.Listen)
	ctrl := field(ctl("device", "id"))
	task := ctl("task", "run", "local", "--", "hostname")
	if task.Status == nil || task.ExitCode == nil || *task.ExitCode != 0 || len(task.Chunks) == 0 || task.Chunks[0].Text == "" {
		t.Fatalf("bad task status %+v", task)
	}
	// The CLI and remote application have distinct exit status contracts.
	failure := []string{"sh", "-c", "exit 7"}
	if runtime.GOOS == "windows" {
		failure = []string{"cmd.exe", "/d", "/c", "exit 7"}
	}
	data, err := command("ractl", append([]string{"task", "run", "local", "--"}, failure...)...).Output()
	var exit *exec.ExitError
	var failed p.Response
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || json.Unmarshal(data, &failed) != nil ||
		failed.Status == nil || failed.ExitCode == nil || *failed.ExitCode != 7 {
		t.Fatalf("remote failure: %v %s", err, data)
	}
	session := ctl("session", "open", "local")
	if session.Status == nil || session.State != "running" {
		t.Fatalf("session failed %+v", session.Status)
	}
	id := session.ID()
	setVar, printVar := "RA_SMOKE=OK", "echo RA_STATE_$RA_SMOKE"
	if runtime.GOOS == "windows" {
		setVar, printVar = "set RA_SMOKE=OK", "echo RA_STATE_%RA_SMOKE%"
	}
	ctl("session", "input", "local", id, "--line", setVar)
	ctl("manager", "stop")
	for {
		var state struct{ Running bool }
		if err := json.Unmarshal(ctl("manager", "status").Data, &state); err != nil {
			t.Fatal(err)
		}
		if !state.Running {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	ctl("session", "input", "local", id, "--line", printVar)
	ctl("session", "input", "local", id, "--line", "exit")
	for {
		result := ctl("session", "status", "local", id)
		if result.Done() {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(50 * time.Millisecond)
	}
	r := ctl("session", "read", "local", id)
	var log strings.Builder
	for _, chunk := range r.Chunks {
		log.Write(chunk.Data)
	}
	if !strings.Contains(log.String(), "RA_STATE_OK") {
		t.Fatal("terminal state lost on reconnect")
	}
	resumed := ctl("session", "read", "local", id, "--resume")
	if len(resumed.Chunks) != 0 {
		t.Fatal("unexpected replay")
	}
	run("ra-host", "", "revoke", ctrl)
	e := command("ractl", "tools", "system", "local").Run()
	if !errors.As(e, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("expected revoked access (3), got %v", e)
	}
}
