package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

func mcpRequest(t *testing.T, h *Engine, control bool, id, tool, args string, want p.Code) json.RawMessage {
	t.Helper()
	request := fmt.Sprintf(`{"id":%q,"tool":%q,"arguments":%s}`, id, tool, args)
	wire := h.MCP(t.Context(), control, []byte(request))
	var r struct {
		ID     string          `json:"id"`
		Error  *p.Fault        `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(wire, &r); err != nil || r.ID != id || len(wire) > mcpFrameLimit {
		t.Fatalf("bad wire reply: %s (%v)", wire, err)
	}
	if want != "" {
		if r.Error == nil || r.Error.Code != want || r.Result != nil {
			t.Fatalf("%s %s: want %s, got %s", tool, args, want, wire)
		}
	} else if r.Error != nil || len(r.Result) == 0 {
		t.Fatalf("%s %s failed: %s", tool, args, wire)
	}
	return r.Result
}

func TestAdminPwshRequestIsOnlyANotice(t *testing.T) {
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	const tool = "request_admin_pwsh"
	const args = `{"command":"Get-Date\nGet-Location"}`
	mcpRequest(t, h, false, p.NewID(), tool, args, p.Denied)
	mcpRequest(t, h, true, p.NewID(), tool, args, p.Unsupported)
	for _, invalid := range []string{`{}`, `{"command":" "}`, `{"command":"\u0000"}`, `{"command":"Get-Date","confirm":true}`} {
		mcpRequest(t, h, true, p.NewID(), tool, invalid, p.Invalid)
	}
	read := h.WatchMCP()
	if runtime.GOOS != "windows" {
		mcpRequest(t, h, true, p.NewID(), tool, args, p.Unsupported)
		return
	}
	resp := mcpRequest(t, h, true, p.NewID(), tool, args, "")
	if !bytes.Contains(resp, []byte(`"executed":false`)) || !bytes.Contains(resp, []byte("UAC")) || bytes.Contains(resp, []byte("task_id")) {
		t.Fatal(string(resp))
	}
	rows := read()
	if len(rows) != 1 || rows[0].Detail != "Get-Date\nGet-Location" || rows[0].TaskID != "" || rows[0].Ended.IsZero() {
		t.Fatal(rows)
	}
}

func TestMCPControlAndArguments(t *testing.T) {
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	for _, tool := range []string{"get_system", "run_command", "stop_task", "take_screenshot", "list_files", "read_file", "write_file", "manage_file"} {
		mcpRequest(t, h, false, p.NewID(), tool, `{}`, p.Denied)
	}
	for _, tc := range []struct{ tool, args string }{
		{"get_system", `{"confirm":true}`},
		{"get_hardware", `{"action":"list"}`},
		{"get_disk", `{"path":"/"}`},
		{"list_software", `{"offset":-1}`},
		{"list_software", `{"query":null}`},
		{"list_processes", `{"limit":0}`},
		{"list_processes", `{"limit":101}`},
		{"run_command", `{"command":" "}`},
		{"run_command", `{"command":"echo hi","timeout_seconds":0}`},
		{"run_command", `{"command":"echo hi","args":[]}`},
		{"stop_task", `{}`},
		{"take_screenshot", `{"display":-1}`},
		{"get_task_status", `{"task_id":""}`},
		{"read_task_output", `{}`},
		{"read_task_output", `{"task_id":"` + p.NewID() + `","offset":-1}`},
		{"get_system", `null`},
	} {
		mcpRequest(t, h, true, p.NewID(), tc.tool, tc.args, p.Invalid)
	}
	mcpRequest(t, h, true, p.NewID(), "run_approved_task", `{"task":"unknown"}`, p.Unsupported)
	mcpRequest(t, h, true, p.NewID(), "start", `{}`, p.Unsupported)
	if h.jobs.HasActiveTask(mcpOwner) {
		t.Fatal("unexpected process launched")
	}
	if r := mcpRequest(t, h, true, p.NewID(), "get_disk", `{}`, ""); !bytes.Contains(r, []byte(`"total"`)) {
		t.Fatalf("expected system disk usage: %s", r)
	}
}

func TestMCPInventory(t *testing.T) {
	for _, tc := range []struct{ module, data, key, want string }{
		{"software", `"ABC.1\r\nother\nabc.2\nabc.3\n[truncated]"`, "lines", "abc.2"},
		{"process", `{"partial":true,"processes":[{"name":"ABC.1"},{"name":"other"},{"name":"abc.2"},{"name":"abc.3"}]}`, "processes", "abc.2"},
	} {
		r := inventoryPage(tc.module, []byte(tc.data), "abc.", 1, 1)
		var page map[string]any
		if err := json.Unmarshal(r.Data, &page); err != nil || page["total"] != float64(3) || page["next_offset"] != float64(2) ||
			page["partial"] != true || page["has_more"] != true || !strings.Contains(fmt.Sprint(page[tc.key]), tc.want) {
			t.Fatalf("%s page: %s, %v", tc.module, r.Data, err)
		}
		r = inventoryPage(tc.module, []byte(tc.data), "none", 0, 30)
		if !bytes.Contains(r.Data, []byte(`"`+tc.key+`":[]`)) || !bytes.Contains(r.Data, []byte(`"has_more":false`)) {
			t.Fatalf("empty page: %s", r.Data)
		}
	}
}

func TestMCPFixture(t *testing.T) {
	fmt.Fprintln(os.Stdout, "mcp-out")
	fmt.Fprintln(os.Stderr, "mcp-err")
}

func TestMCPLocalTaskAndRecovery(t *testing.T) {
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	command := "echo mcp-out; echo mcp-err >&2"
	if runtime.GOOS == "windows" {
		command = `Write-Output "mcp-out"; [Console]::Error.WriteLine('mcp-err')`
	}
	input, _ := json.Marshal(map[string]any{"command": command, "dir": t.TempDir(), "timeout_seconds": 10})
	call := func(tool, args string) json.RawMessage {
		return mcpRequest(t, h, true, p.NewID(), tool, args, "")
	}
	id := p.NewID()
	start := func() json.RawMessage {
		return mcpRequest(t, h, true, id, "run_command", string(input), "")
	}
	var status p.Status
	first := start()
	if err := json.Unmarshal(first, &status); err != nil || status.TaskID == "" || status.State != "running" {
		t.Fatalf("start: %s %v", first, err)
	}
	if !bytes.Equal(first, start()) {
		t.Fatal("duplicate request changed the launch receipt")
	}
	mcpRequest(t, h, true, id, "run_command", `{"command":"echo other"}`, p.Conflict)
	if r := h.jobs.Do(t.Context(), "cli", p.Request{Op: "status", ID: status.TaskID}); r.Error == nil || r.Error.Code != p.Missing {
		t.Fatal("CLI owner accessed MCP task")
	}
	cli := h.jobs.Do(t.Context(), "cli", p.Request{Op: "start", Args: []string{os.Args[0], "-test.run=^TestMCPFixture$"}, CloseStdin: true})
	if cli.Status == nil {
		t.Fatal(cli.Error)
	}
	mcpRequest(t, h, true, p.NewID(), "get_task_status", `{"task_id":"`+cli.TaskID+`"}`, p.Missing)
	args := `{"task_id":"` + status.TaskID + `"}`
	deadline := time.Now().Add(8 * time.Second)
	for !status.Done() {
		if err := json.Unmarshal(call("get_task_status", args), &status); err != nil || time.Now().After(deadline) {
			t.Fatalf("task did not finish: %+v, %v", status, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status.ExitCode == nil || *status.ExitCode != 0 {
		t.Fatalf("task failed: %+v", status)
	}
	all := string(call("get_task_status", `{}`))
	if !strings.Contains(all, id) || !strings.Contains(all, status.TaskID) || strings.Contains(all, "mcp-out") || strings.Contains(all, cli.TaskID) {
		t.Fatalf("wrong task list: %s", all)
	}
	out := string(call("read_task_output", args))
	if !strings.Contains(out, "mcp-out") || !strings.Contains(out, "mcp-err") || strings.Contains(out, `"data":`) {
		t.Fatalf("wrong log streams: %s", out)
	}
}

func TestMCPOutputByteCursor(t *testing.T) {
	for _, data := range [][]byte{[]byte(strings.Repeat("a", 8191) + "界"), bytes.Repeat([]byte{0x80}, 9000)} {
		s := &p.Status{NextOffset: 100 + int64(len(data)), Gap: true, FirstOffset: 100, Chunks: []p.Chunk{{Stream: "stdout", Data: data}}}
		r := mcpTaskResult(p.Response{Status: s}, true)
		var result p.Status
		if err := json.Unmarshal(r.Data, &result); err != nil || !result.Gap || result.NextOffset < 100+8191 || result.NextOffset > 100+8192 {
			t.Fatalf("cursor: %d, %v", result.NextOffset, err)
		}
		if data[0] == 'a' && result.NextOffset != 100+8191 {
			t.Fatal("split UTF-8 rune")
		}
	}
}

func TestAdminReviewMustBeComplete(t *testing.T) {
	for _, command := range []string{"Get-Date\x00", "Get-Date\rGet-Location", "Get-Date\u202e", "Write-Output password=example", strings.Repeat("x", 1501), strings.Repeat("Get-Date\n", 16)} {
		if reviewablePowerShell(command) {
			t.Fatal("accepted ambiguous review")
		}
	}
	if !reviewablePowerShell("Get-Date\r\nGet-Location") {
		t.Fatal("CRLF")
	}
}
