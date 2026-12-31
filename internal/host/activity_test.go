package host

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

func TestMCPActivityFollowsProcess(t *testing.T) {
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	read := h.WatchMCP()
	cmd := "echo before; sleep 1; echo after >&2; exit 7"
	if runtime.GOOS == "windows" {
		cmd = "Write-Output before; Start-Sleep -Seconds 1; [Console]::Error.WriteLine('after'); exit 7"
	}
	args, _ := json.Marshal(map[string]string{"command": cmd})
	mcpRequest(t, h, true, p.NewID(), "run_command", string(args), "")
	var live bool
	deadline := time.Now().Add(10 * time.Second)
	for {
		a := read()[0]
		if a.Detail != cmd || a.TaskID == "" {
			t.Fatal(a)
		}
		if !a.Ended.IsZero() {
			if !live || a.ExitCode == nil || *a.ExitCode != 7 || a.Failure == "" || !strings.Contains(a.Output, "after") {
				t.Fatal(a)
			}
			r := h.jobs.Do(t.Context(), mcpOwner, p.Request{Op: "read", ID: a.TaskID})
			if r.Error != nil || r.EndOffset != a.Offset || len(r.Chunks) == 0 || !strings.Contains(string(r.Chunks[0].Data), "before") {
				t.Fatal("preview interfered with remote output")
			}
			break
		}
		live = live || strings.Contains(a.Output, "before")
		if time.Now().After(deadline) {
			t.Fatal("missing exit")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestActivitySafeFieldsAndBound(t *testing.T) {
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	read := h.WatchMCP()
	for i := 0; i < 70; i++ {
		mcpRequest(t, h, true, p.NewID(), "write_file", `{"path":"file.txt","data":"private","offset":-1}`, p.Invalid)
	}
	rows := read()
	if len(rows) != 64 || rows[0].Seq != 70 || rows[0].Detail != "file.txt" || rows[0].Failure != "invalid_argument" || rows[0].Output != "" {
		t.Fatal(rows[0])
	}
}

func TestRedactedActivityPreview(t *testing.T) {
	id := p.NewID()
	l := new(activityLog)
	var args mcpArgs
	if err := json.Unmarshal([]byte(`{"path":"notes.txt","data":"secret-file-body","chars":"secret-stdin","nested":{"authorization":"secret-credential"}}`), &args); err != nil {
		t.Fatal(err)
	}
	a := l.begin(id, "write_file", args)
	result := json.RawMessage(`{"written":14,"auth":{"access_token":"secret-credential"}}`)
	l.finish(a, result, nil)
	if strings.Contains(a.Input+a.Result, "secret-") || !strings.Contains(a.Input, id) || !strings.Contains(a.Result, "written") || a.ResultBytes != len(result) || !json.Valid([]byte(a.Input)) {
		t.Fatalf("unsafe or invalid preview")
	}
	if strings.Contains(resultPreview("take_screenshot", []byte(`{"data":"secret-image"}`)), "secret-image") {
		t.Fatal("screenshot included")
	}
	if strings.Contains(RedactActivity("curl --password testpassword"), "testpassword") {
		t.Fatal("password included")
	}
}
