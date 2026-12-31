package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remoteagent/internal/host"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

func TestReconnectWhileTaskRuns(t *testing.T) {
	seconds := 2
	if os.Getenv("RA_LONG_TEST") == "1" {
		seconds = 28
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Duration(seconds+15)*time.Second)
	defer cancel()
	peers := make(chan *websocket.Conn, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err == nil {
			peers <- ws
		}
	}))
	defer server.Close()
	client, err := New(server.URL, "reconnect", fakeToken)
	if err != nil {
		t.Fatal(err)
	}
	engine := host.New(nil, nil, session.Defaults())
	defer engine.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		client.Run(ctx, func(c context.Context, b []byte) []byte { return engine.MCP(c, true, b) }, func(error) {})
	}()
	defer func() { cancel(); <-done }()
	connect := func() *websocket.Conn {
		select {
		case ws := <-peers:
			return ws
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return nil
		}
	}
	ws := connect()
	call := func(tool string, args map[string]any) json.RawMessage {
		id := p.NewID()
		b, _ := json.Marshal(map[string]any{"id": id, "tool": tool, "arguments": args})
		if err := ws.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
		_, data, err := ws.Read(ctx)
		var reply struct {
			ID     string
			Result json.RawMessage
		}
		if err != nil || json.Unmarshal(data, &reply) != nil || reply.ID != id || reply.Result == nil {
			t.Fatalf("%s %v", data, err)
		}
		return reply.Result
	}
	command := fmt.Sprintf("sleep %d; echo survived", seconds)
	if runtime.GOOS == "windows" {
		command = fmt.Sprintf("Start-Sleep -Seconds %d; Write-Output survived", seconds)
	}
	var status p.Status
	if err := json.Unmarshal(call("run_command", map[string]any{"command": command}), &status); err != nil || !p.ValidID(status.TaskID) {
		t.Fatal("task not started")
	}
	ws.CloseNow()
	ws = connect()
	defer ws.CloseNow()
	args := map[string]any{"task_id": status.TaskID}
	for !status.Done() {
		if err := json.Unmarshal(call("get_task_status", args), &status); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
	}
	if status.ExitCode == nil || *status.ExitCode != 0 || !strings.Contains(string(call("read_task_output", args)), "survived") {
		t.Fatal("lost output across reconnect")
	}
}
