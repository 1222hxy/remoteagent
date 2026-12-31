package host

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"runtime"
	"strings"
	"testing"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

func TestScreenEncoding(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3840, 2160))
	res := screenResult(img, 1, 2)
	var got struct {
		Data                   []byte
		Width, Height, Display int
		MIME                   string `json:"mime_type"`
	}
	if err := json.Unmarshal(res.Data, &got); err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(got.Data))
	if err != nil || got.MIME != "image/jpeg" || got.Display != 1 || got.Width != cfg.Width || got.Height != cfg.Height || cfg.Width != 1920 || cfg.Height != 1080 || len(got.Data) > 1<<20 {
		t.Fatalf("invalid JPEG size %dx%d %v", cfg.Width, cfg.Height, err)
	}
}

func TestMCPFileSafety(t *testing.T) {
	t.Chdir(t.TempDir())
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	call := func(tool, args string, code p.Code) string {
		t.Helper()
		return string(mcpRequest(t, h, true, p.NewID(), tool, args, code))
	}
	call("write_file", `{"path":"test.txt","data":"a界b"}`, "")
	call("write_file", `{"path":"test.txt","data":"replace"}`, p.Conflict)
	call("write_file", `{"path":"test.txt","data":"z","offset":4}`, p.Conflict)
	call("write_file", `{"path":"test.txt","data":"z","offset":5,"overwrite":true}`, p.Invalid)
	call("write_file", `{"path":"test.txt","encoding":"base64","data":"?"}`, p.Invalid)
	call("write_file", `{"path":"test.txt","overwrite":true}`, p.Invalid)
	call("read_file", `{"path":"test.txt","offset":2}`, p.Invalid)
	first := call("read_file", `{"path":"test.txt","length":3}`, "")
	if !strings.Contains(first, `"data":"a"`) || !strings.Contains(first, `"next_offset":1`) {
		t.Fatal(first)
	}
	appendID := p.NewID()
	for range 2 {
		mcpRequest(t, h, true, appendID, "write_file", `{"path":"test.txt","offset":5,"data":"!"}`, "")
	}
	if r := call("read_file", `{"path":"test.txt","offset":1}`, ""); !strings.Contains(r, `"data":"界b!"`) {
		t.Fatal(r)
	}
	call("write_file", `{"path":"test.txt","overwrite":true,"data":"new"}`, "")
	if r := call("read_file", `{"path":"test.txt"}`, ""); !strings.Contains(r, `"data":"new"`) {
		t.Fatal(r)
	}
	call("write_file", `{"path":"other","data":""}`, "")
	call("manage_file", `{"action":"move","path":"test.txt","destination":"other"}`, p.Conflict)
	call("manage_file", `{"action":"delete","path":"other","recursive":true}`, p.Invalid)
	if r := call("list_files", `{"limit":1}`, ""); !strings.Contains(r, `"has_more":true`) {
		t.Fatal(r)
	}
}

func TestMCPStop(t *testing.T) {
	h := New(nil, nil, session.Defaults())
	defer h.Close()
	args := `{"command":"exec sleep 20"}`
	if runtime.GOOS == "windows" {
		args = `{"command":"Start-Sleep -Seconds 20"}`
	}
	raw := mcpRequest(t, h, true, p.NewID(), "run_command", args, "")
	var status p.Status
	if err := json.Unmarshal(raw, &status); err != nil || status.State != "running" {
		t.Fatalf("start %s %v", raw, err)
	}
	stopped := mcpRequest(t, h, true, p.NewID(), "stop_task", `{"task_id":"`+status.TaskID+`"}`, "")
	if err := json.Unmarshal(stopped, &status); err != nil || status.State != "terminated" {
		t.Fatalf("stop %s %v", stopped, err)
	}
}
