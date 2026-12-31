package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

func TestDeferredToolSurvivesCancellation(t *testing.T) {
	dir := t.TempDir()
	h := New(nil, nil, session.Defaults())
	h.EnableAudit(dir)
	request, cancel := context.WithCancel(t.Context())
	var runs atomic.Int32
	release := make(chan struct{})
	id := p.NewID()
	submit := func() p.Response {
		return h.submit(request, id, "search_files", mcpArgs{"query": []byte(`"private-input"`)}, 0, time.Minute, func(ctx context.Context, progress func(int64, int64)) p.Response {
			runs.Add(1)
			select {
			case <-release:
				return p.OK(map[string]string{"out": "private-output"})
			case <-ctx.Done():
				return p.Fail(p.Cancelled, "cancelled")
			}
		})
	}
	first := submit()
	second := submit()
	cancel()
	close(release)
	var s p.Status
	if !bytes.Equal(first.Data, second.Data) || json.Unmarshal(first.Data, &s) != nil || !p.ValidID(s.TaskID) {
		t.Fatal("invalid launch receipt")
	}
	if status, ok := h.jobs.Await(t.Context(), mcpOwner, s.TaskID); !ok || status.State != "exited" || runs.Load() != 1 {
		t.Fatal(status)
	}
	out := mcpRequest(t, h, true, p.NewID(), "read_task_output", `{"task_id":"`+s.TaskID+`"}`, "")
	if !strings.Contains(string(out), `"result":{"out":"private-output"}`) {
		t.Fatal(string(out))
	}
	h.Close()
	log, err := os.ReadFile(filepath.Join(dir, "mcp-audit.jsonl"))
	if err != nil || bytes.Contains(log, []byte("private-")) {
		t.Fatal("audit leaked content", err)
	}
	other := New(nil, nil, session.Defaults())
	other.EnableAudit(dir)
	defer other.Close()
	history := mcpRequest(t, other, true, p.NewID(), "get_task_history", `{}`, "")
	if !strings.Contains(string(history), s.TaskID) || !strings.Contains(string(history), "exited") {
		t.Fatal(string(history))
	}
}

func TestSoftwareCacheRefresh(t *testing.T) {
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	// Simulate a slow scan already in progress. Both requests must be able
	// to use the previous inventory without waiting for that scan.
	flight := &scanFlight{done: make(chan struct{}), result: p.OK("Demo new\nOther new")}
	h.software.data = p.OK("Demo old\nOther old").Data
	h.software.updated = time.Now().Add(-3 * time.Minute)
	h.software.flight = flight
	var ids []string
	for _, query := range []string{"demo", "other"} {
		wire := mcpRequest(t, h, true, p.NewID(), "list_software", `{"query":"`+query+`"}`, "")
		var page struct {
			Age   int    `json:"cache_age_seconds"`
			ID    string `json:"refresh_task_id"`
			Lines []string
		}
		if json.Unmarshal(wire, &page) != nil || page.Age < 180 || !p.ValidID(page.ID) || len(page.Lines) != 1 || strings.ToLower(page.Lines[0]) != query+" old" {
			t.Fatal(string(wire))
		}
		ids = append(ids, page.ID)
	}
	close(flight.done)
	for i, id := range ids {
		if status, ok := h.jobs.Await(t.Context(), mcpOwner, id); !ok || status.State != "exited" {
			t.Fatal(status)
		}
		out := mcpRequest(t, h, true, p.NewID(), "read_task_output", `{"task_id":"`+id+`"}`, "")
		if !strings.Contains(string(out), []string{`"lines":["Demo new"]`, `"lines":["Other new"]`}[i]) {
			t.Fatal(string(out))
		}
	}
}

func TestMultiChunkProgress(t *testing.T) {
	t.Chdir(t.TempDir())
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	const size = 4<<20 + 119
	src := bytes.Repeat([]byte{0xab, 0x00, 0xfa, 0xfe}, size/4+1)[:size]
	for off := 0; off < size; off += fileChunk {
		end := min(size, off+fileChunk)
		args := fmt.Sprintf(`{"path":"transfer.bin","encoding":"base64","offset":%d,"total_bytes":%d,"data":"%s"}`, off, size, base64.StdEncoding.EncodeToString(src[off:end]))
		wire := mcpRequest(t, h, true, p.NewID(), "write_file", args, "")
		var r struct {
			Next     int     `json:"next_offset"`
			Percent  float64 `json:"progress_percent"`
			Complete bool
		}
		if json.Unmarshal(wire, &r) != nil || r.Next != end || r.Complete != (end == size) || (r.Percent == 100) != r.Complete {
			t.Fatal(string(wire))
		}
	}
	var got []byte
	for len(got) < size {
		args := fmt.Sprintf(`{"path":"transfer.bin","encoding":"base64","offset":%d}`, len(got))
		reply := mcpRequest(t, h, true, p.NewID(), "read_file", args, "")
		var r struct{ Data []byte }
		if json.Unmarshal(reply, &r) != nil || len(r.Data) == 0 {
			t.Fatal("empty transfer")
		}
		got = append(got, r.Data...)
	}
	if !bytes.Equal(got, src) {
		t.Fatal("roundtrip mismatch")
	}
}

func TestDownloadAndSearch(t *testing.T) {
	t.Chdir(t.TempDir())
	body := []byte("hello\nfirst demo\n第二行\n")
	sum := sha256.Sum256(body)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
	defer server.Close()
	var n int64
	run := func(digest string) p.Response {
		return fetchFile(t.Context(), server.Client(), server.URL, "file.txt", digest, func(progress, total int64) { n = progress })
	}
	if run("wrong").Error == nil {
		t.Fatal("accepted wrong digest")
	}
	if r := run(hex.EncodeToString(sum[:])); r.Error != nil || n != int64(len(body)) {
		t.Fatal(r.Error, n)
	}
	if run("").Error.Code != p.Conflict {
		t.Fatal("replaced existing file")
	}
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	for _, name := range []string{"other.txt", ".hidden.txt"} {
		if err := os.WriteFile(name, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ tool, args, want string }{
		{"search_files", `{"pattern":"*.TXT","limit":1}`, `"has_more":true`},
		{"search_files", `{"pattern":"*.txt","offset":1}`, `"other.txt"`},
		{"grep_files", `{"query":"DEMO$"}`, `"line":2`},
		{"read_lines", `{"path":"file.txt","start_line":2,"limit":1}`, `"next_line":3`},
	} {
		b := string(mcpRequest(t, h, true, p.NewID(), tc.tool, tc.args, ""))
		if !strings.Contains(b, tc.want) || strings.Contains(b, ".hidden") {
			t.Fatal(b)
		}
	}
	mcpRequest(t, h, true, p.NewID(), "grep_files", `{"query":"("}`, p.Invalid)
	mcpRequest(t, h, true, p.NewID(), "download_file", `{"url":"http://example.invalid","path":"x"}`, p.Invalid)
}
