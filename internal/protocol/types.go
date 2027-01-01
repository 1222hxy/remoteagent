// Package protocol defines the authenticated application protocol and CLI result contract.
package protocol

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
)

var relayBearer = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func ValidRelayToken(s string) bool {
	return len(s) >= 32 && len(s) <= 4096 && relayBearer.MatchString(s)
}

const (
	Version     = 1
	MaxRequest  = 256 << 10
	MaxResponse = 8 << 20
	ReadSize    = 64 << 10
	MaxInput    = 32 << 10
)

type Code string

const (
	Timeout      Code = "timeout"
	Cancelled    Code = "cancelled"
	Invalid      Code = "invalid_argument"
	Denied       Code = "access_denied"
	Unreachable  Code = "unreachable"
	Unknown      Code = "result_unknown"
	Unsupported  Code = "unsupported"
	Confirmation Code = "confirmation_required"
	Missing      Code = "not_found"
	Conflict     Code = "conflict"
	Failure      Code = "failed"
	Busy         Code = "busy"
)

type Fault struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

func (f *Fault) Error() string { return fmt.Sprintf("%s: %s", f.Code, f.Message) }
func (f *Fault) Exit() int {
	switch f.Code {
	case Invalid, Confirmation:
		return 2
	case Denied:
		return 3
	case Unreachable:
		return 4
	case Unknown:
		return 5
	case Unsupported:
		return 6
	}
	return 1
}
func NewID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
func ValidID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

type Request struct {
	Version    int      `json:"version"`
	Op         string   `json:"op"`
	RequestID  string   `json:"request_id,omitempty"`
	ID         string   `json:"id,omitempty"`
	Args       []string `json:"args,omitempty"`
	Dir        string   `json:"dir,omitempty"`
	PTY        bool     `json:"pty,omitempty"`
	CloseStdin bool     `json:"close_stdin,omitempty"`
	Cols       int      `json:"cols,omitempty"`
	Rows       int      `json:"rows,omitempty"`
	TimeoutMS  int64    `json:"timeout_ms,omitempty"`
	Offset     int64    `json:"offset,omitempty"`
	TotalBytes int64    `json:"total_bytes,omitempty"`
	WaitMS     int      `json:"wait_ms,omitempty"`
	Input      []byte   `json:"input,omitempty"`
	Seq        uint64   `json:"input_seq,omitempty"`
	Name       string   `json:"name,omitempty"`
	Action     string   `json:"action,omitempty"`
	Confirm    bool     `json:"confirm,omitempty"`
	Code       string   `json:"code,omitempty"`
}

func (q Request) Mutating() bool {
	switch q.Op {
	case "probe", "lookup", "list", "read", "status":
		return false
	case "tools":
		// All tools require explicit confirmation for any change. A query
		// or a preview can be repeated safely on a replacement connection.
		return q.Confirm
	default:
		return true
	}
}

type Chunk struct {
	Stream string `json:"stream"`
	Data   []byte `json:"data"`
	// Text is rendered by the CLI for complete UTF-8 chunks. Data is always lossless.
	Text string `json:"text,omitempty"`
}
type Progress struct {
	Completed int64 `json:"completed_bytes"`
	Total     int64 `json:"total_bytes,omitempty"`
}

type Status struct {
	Tool        string    `json:"tool,omitempty"`
	Progress    *Progress `json:"progress,omitempty"`
	ToolError   *Fault    `json:"tool_error,omitempty"`
	TaskID      string    `json:"task_id,omitempty"`
	SessionID   string    `json:"session_id,omitempty"`
	State       string    `json:"state"`
	Started     string    `json:"started"`
	PTY         bool      `json:"pty"`
	ExitCode    *int      `json:"exit_code"`
	Reason      string    `json:"reason,omitempty"`
	NextOffset  int64     `json:"next_offset"`
	EndOffset   int64     `json:"end_offset"`
	FirstOffset int64     `json:"first_offset"`
	Gap         bool      `json:"gap"`
	LastInput   uint64    `json:"last_input"`
	Chunks      []Chunk   `json:"chunks,omitempty"`
}

func (s Status) ID() string {
	if s.TaskID != "" {
		return s.TaskID
	}
	return s.SessionID
}
func (s Status) Done() bool { return s.State != "" && s.State != "running" && s.State != "starting" }

type Response struct {
	Version   int    `json:"version"`
	Device    string `json:"device,omitempty"`
	Route     string `json:"route,omitempty"`
	Mode      string `json:"mode,omitempty"`
	LatencyMS *int64 `json:"latency_ms,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	*Status
	Data  json.RawMessage `json:"data,omitempty"`
	Error *Fault          `json:"error,omitempty"`
}

func OK(v any) Response {
	data, err := json.Marshal(v)
	if err != nil || len(data) > MaxResponse-1024 {
		return Fail(Failure, "结果过大或无法序列化")
	}
	return Response{Version: Version, Data: data}
}
func Fail(code Code, format string, args ...any) Response {
	return Response{Version: Version, Error: &Fault{Code: code, Message: fmt.Sprintf(format, args...)}}
}
func Uncertain(id string) Response {
	return Response{Version: Version, RequestID: id, Error: &Fault{Code: Unknown, Message: "无法确认操作结果，未自动重发", Hint: "请先用原请求编号查询或核对目标端状态。"}}
}

// ValidRead permits advancing only across the bytes in the reply or an explicit cache gap.
func (s *Status) ValidRead(id string, offset int64) bool {
	if s == nil || s.ID() != id || s.State == "" || s.NextOffset < s.FirstOffset || s.NextOffset > s.EndOffset {
		return false
	}
	start := s.NextOffset
	for _, chunk := range s.Chunks {
		start -= int64(len(chunk.Data))
	}
	if start < s.FirstOffset || (start == s.NextOffset && start < s.EndOffset) {
		return false
	}
	if s.Gap {
		return start == s.FirstOffset && offset < start
	}
	return offset < 0 || offset == start
}
