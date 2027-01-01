package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"remoteagent/internal/control"
	p "remoteagent/internal/protocol"
)

type healthState struct {
	epoch            uint64
	started, offline bool
	latency          string
}
type healthTick struct{}
type healthReply struct {
	epoch uint64
	result
}
type hostInfo struct {
	ID, Hostname, OS, Arch string
	Version                string `json:"host_version"`
}

func pingLater() tea.Cmd {
	return tea.Tick(3*time.Second, func(time.Time) tea.Msg { return healthTick{} })
}

// Health checks never share the interactive request's busy or cancellation
// state. A newer disconnect or a target change invalidates a pending reply.
func (m *model) ping() tea.Cmd {
	if m.target.Name == "" || m.target.Pin == "" || m.lineMode {
		m.health.started = false
		return nil
	}
	if m.stopping {
		return pingLater()
	}
	q := control.Command{Action: "remote", Device: m.target.Name, Pin: m.target.Pin, Call: p.Request{Op: "probe"}}
	epoch, parent, send := m.health.epoch, m.ctx, m.send
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 7*time.Second)
		defer cancel()
		return healthReply{epoch, perform(ctx, send, q)}
	}
}

func perform(ctx context.Context, send sender, q control.Command) result {
	start := time.Now()
	r := send(ctx, q)
	if q.Call.Op == "probe" && r.Error == nil && r.LatencyMS == nil {
		// Older managers do not return the winning leg's measurement.
		ms := time.Since(start).Milliseconds()
		r.LatencyMS = &ms
	}
	return result{q, r}
}
func latencyText(ms int64) string {
	if ms == 0 {
		return "<1 ms"
	}
	return fmt.Sprintf("%d ms", ms)
}

func (m *model) disconnect() {
	m.health.epoch++
	m.health.offline = true
	m.health.latency = ""
	m.platform, m.route = "", ""
	m.input.Placeholder = m.Text("已断开，输入 /info 重试或 /pair 切换设备", "Disconnected. /info retry or /pair switch device")
}
func (m *model) verified(q control.Command, r p.Response) (hostInfo, bool) {
	var info hostInfo
	if r.Error != nil || q.Pin == "" || q.Pin != m.target.Pin || json.Unmarshal(r.Data, &info) != nil || info.ID != q.Pin || (info.OS != "windows" && info.OS != "linux") {
		m.disconnect()
		return info, false
	}
	m.platform = info.OS
	m.route = m.routeLabel(r.Route, r.Mode)
	m.health.offline = false
	m.health.latency = ""
	if r.LatencyMS != nil {
		m.health.latency = latencyText(*r.LatencyMS)
	}
	m.input.Placeholder = m.Text(m.shell()+" 命令，如 hostname   ·   空行回车打开菜单", m.shell()+" command, e.g. hostname   |   Enter for menu")
	return info, true
}
