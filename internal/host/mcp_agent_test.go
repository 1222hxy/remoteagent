package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

func TestDiagnosticsAndOffsets(t *testing.T) {
	prefix := strings.Repeat("ok example/pkg\r\n", 10000) + "0 failures\r\n"
	raw := []byte(prefix + "\x1b[31merror: 请求失败\x1b[0m\r\ntrace\ntrace\nend\n")
	s := summarizeLog(t.Context(), raw, 17, "summary", nil, 40, 2, 8192)
	if s.Errors != 1 || s.Passed != 10000 || len(s.Lines) != 4 || s.Lines[2].Offset != int64(len(prefix)+17) || s.Lines[2].Text != "error: 请求失败" || s.Lines[3].Repeat != 2 {
		t.Fatalf("%+v", s)
	}
	encoded, _ := json.Marshal(s)
	t.Logf("%d bytes to %d bytes in summary", len(raw), len(encoded))
	if len(encoded) > 1024 {
		t.Fatal("unexpectedly large summary")
	}
	tiny := summarizeLog(t.Context(), raw, 0, "errors", nil, 1, 2, 10)
	if len(tiny.Lines) != 1 || !strings.HasPrefix(tiny.Lines[0].Text, "error") || !utf8.ValidString(tiny.Lines[0].Text) || !tiny.Truncated {
		t.Fatal(tiny)
	}
	tail := summarizeLog(t.Context(), raw, 0, "tail", regexp.MustCompile("trace|end"), 2, 0, 8192)
	if tail.Matched != 3 || len(tail.Lines) != 2 || tail.Lines[0].Repeat != 2 || tail.Lines[1].Text != "end" {
		t.Fatal(tail)
	}
	ok := summarizeLog(t.Context(), []byte("0 errors\nfail 0\nno errors\n0 failed\n"), 0, "errors", nil, 20, 2, 8192)
	if ok.Errors != 0 || len(ok.Lines) != 0 {
		t.Fatal(ok)
	}
}

func TestBatchedFilesAndEdits(t *testing.T) {
	t.Chdir(t.TempDir())
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	events := h.WatchMCP()
	call := func(tool, args string, want p.Code) json.RawMessage {
		return mcpRequest(t, h, true, p.NewID(), tool, args, want)
	}
	for _, dir := range []string{"a", "a/sub", "a/.hidden", "ignore"} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const original = "abc世界\r\nfoo foo\r\n"
	for path, content := range map[string]string{"a/source": original, "a/sub/deep": "deep", "a/.hidden/x": "hidden", "binary": "\x00x", "ignore/y": "ignored"} {
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	b := call("read_multiple_files", `{"paths":["a/source","missing","binary"],"max_bytes_per_file":4}`, "")
	var batch struct {
		Files []struct {
			Data  string
			Error *p.Fault
			Next  int `json:"next_offset"`
		}
	}
	if json.Unmarshal(b, &batch) != nil || len(batch.Files) != 3 || batch.Files[0].Data != "abc" || batch.Files[0].Next != 3 || batch.Files[1].Error == nil || batch.Files[1].Error.Code != p.Missing || batch.Files[2].Error == nil {
		t.Fatal(string(b))
	}
	tree := string(call("directory_tree", `{"depth":2,"exclude":["ignore"],"limit":3}`, ""))
	if !strings.Contains(tree, `"entries":["a/","a/source","a/sub/"]`) || !strings.Contains(tree, `"has_more":true`) {
		t.Fatal(tree)
	}
	page := string(call("directory_tree", `{"depth":2,"exclude":["ignore"],"offset":3}`, ""))
	if !strings.Contains(page, `"entries":["binary"]`) {
		t.Fatal(page)
	}
	check := func(want string) {
		data, err := os.ReadFile("a/source")
		if err != nil || string(data) != want {
			t.Fatal(string(data), err)
		}
	}
	call("edit_file", `{"path":"a/source","edits":[{"old_text":"abc","new_text":"x"},{"old_text":"foo","new_text":"y"}]}`, p.Conflict)
	call("edit_file", `{"path":"a/source","edits":[{"old_text":"abc"}]}`, p.Invalid)
	call("edit_file", `{"path":"a/source","edits":[{"old_text":"","new_text":"oops"}]}`, p.Invalid)
	check(original)
	const args = `"path":"a/source","edits":[{"old_text":"abc","new_text":"step1"},{"old_text":"step1世界","new_text":"replaced"}]`
	dry := call("edit_file", "{"+args+`,"dry_run":true}`, "")
	check(original)
	var plan struct {
		Hash string `json:"before_sha256"`
	}
	if json.Unmarshal(dry, &plan) != nil || len(plan.Hash) != 64 {
		t.Fatal(string(dry))
	}
	apply := fmt.Sprintf("{%s,\"expected_sha256\":%q}", args, plan.Hash)
	id := p.NewID()
	done := mcpRequest(t, h, true, id, "edit_file", apply, "")
	again := mcpRequest(t, h, true, id, "edit_file", apply, "")
	if !bytes.Equal(done, again) || !bytes.Contains(done, []byte(`"applied":true`)) {
		t.Fatal(string(done), string(again))
	}
	call("edit_file", apply, p.Conflict)
	check("replaced\r\nfoo foo\r\n")
	for _, e := range events() {
		if strings.Contains(e.Input+e.Result, "step1") || strings.Contains(e.Input+e.Result, "replaced") {
			t.Fatal("activity leaked replacement")
		}
	}
}

func TestBatchFrameBudget(t *testing.T) {
	t.Chdir(t.TempDir())
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	if err := os.WriteFile("large", bytes.Repeat([]byte("<"), 16384), 0600); err != nil {
		t.Fatal(err)
	}
	data := mcpRequest(t, h, true, p.NewID(), "read_multiple_files", `{"paths":["large","large"],"max_bytes_per_file":16384}`, "")
	if !bytes.Contains(data, []byte(`"has_more":true`)) || !bytes.Contains(data, []byte(`"next_index":1`)) {
		t.Fatal("batch pagination failed")
	}
}
