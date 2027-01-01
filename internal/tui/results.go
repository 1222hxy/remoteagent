package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/routing"
)

func (m *model) receiptHint(q control.Command) {
	app := "ractl"
	if m.unified {
		app = "RemoteAgent"
	}
	m.print(m.Text("  核对回执  %s request lookup %s %s", "  Check receipt: %s request lookup %s %s"), app, q.Device, q.Call.RequestID)
}

func (m *model) routeLabel(kind, mode string) string {
	for _, r := range m.target.Routes {
		if !r.AutoLAN {
			continue
		}
		switch kind + "/" + mode {
		case "lan/direct":
			return m.Text("局域网直连", "Direct LAN")
		case "workers/relay":
			return m.Text("云端中转", "Cloud relay")
		case "webapi/relay":
			return m.Text("甲骨文中转", "Oracle relay")
		}
	}
	return kind + "/" + mode
}

func (m *model) receive(q control.Command, r p.Response) tea.Cmd {
	if r.Error == nil && r.Route != "" && r.Mode != "" {
		m.route = m.routeLabel(r.Route, r.Mode)
	}
	if q.Action == "route-status" {
		var paths []routing.Path
		if json.Unmarshal(r.Data, &paths) == nil {
			for _, path := range paths {
				state := m.Text("离线 ", "Offline ") + path.Problem
				if m.Language == English && !ascii(path.Problem) {
					state = "Offline"
				}
				if path.Online {
					state = fmt.Sprintf("%d ms", path.Latency)
				}
				if path.Active {
					m.route = m.routeLabel(path.Kind, path.Mode)
					state += m.Text(" · 当前", " | active")
				}
				m.print("  %s  %s  %s", m.routeLabel(path.Kind, path.Mode), path.Address, state)
			}
		}
	}
	if r.Error != nil {
		if r.Error.Code == p.Conflict || r.Error.Code == p.Denied {
			m.platform = ""
		}
		m.print("%s", m.fault(r.Error))
		if q.Call.Op == "probe" && m.unified {
			m.print("%s", m.Text("  请确认被控端已启动。输入 /info 重试，或 /pair 选择其他设备。", "  Check that the host is running. Use /info to retry or /pair to select another device."))
		}
		if q.Call.Op == "start" {
			m.receiptHint(q)
		}
		if q.Call.Op == "read" {
			m.print(m.Text("  继续查看  /logs %s", "  Follow with /logs %s"), q.Call.ID)
		}
		return nil
	}
	if q.Action == "id" {
		var id string
		if json.Unmarshal(r.Data, &id) == nil {
			m.print("%s\n%s", m.Text("主控指纹", "Controller fingerprint"), id)
		}
		return nil
	}
	if q.Action == "devices" {
		var list struct{ Devices []config.Device }
		if json.Unmarshal(r.Data, &list) != nil {
			m.print("%s", m.Text("× 无法解析设备列表", "! Invalid device list"))
			return nil
		}
		m.devices = list.Devices
		if q.Value != "" || len(m.devices) == 0 {
			m.platform, m.route = "", ""
			m.target = config.Device{}
			m.history, m.jobs = nil, nil
			m.input.Placeholder = m.Text("输入 / 查看命令", "Type / for commands")
			m.reset()
		}
		if q.Value != "" {
			for _, d := range m.devices {
				if d.Name == q.Value {
					m.target = d
					return m.probe()
				}
			}
			m.print(m.Text("× 未登记设备 %s", "! Unknown device: %s"), q.Value)
		}
		if len(m.devices) == 0 {
			m.print("%s", m.Text("○ 暂无已登记设备。在另一台电脑选择被控端，再输入 /pair 配对。", "* No devices. Select Host on the other computer, then use /pair here."))
		} else {
			m.set("/devices ")
		}
		return nil
	}
	switch q.Call.Op {
	case "probe":
		var info struct {
			ID, Hostname, OS, Arch string
			Version                string `json:"host_version"`
		}
		if json.Unmarshal(r.Data, &info) != nil || info.ID != q.Pin || (info.OS != "windows" && info.OS != "linux") {
			m.print("%s", m.Text("× 无法核对目标指纹或系统，请用 /devices 重新选择", "! Could not verify the fingerprint or OS. Select again with /devices."))
			return nil
		}
		m.platform = info.OS
		m.route = m.routeLabel(r.Route, r.Mode)
		m.input.Placeholder = m.Text("输入远端命令，或按 / 查看操作", "Enter a remote command or type / for options")
		m.print(m.Text("● %s  ·  %s  ·  %s/%s  ·  v%s  ·  %s\n  %s", "* %s  |  %s  |  %s/%s  |  v%s  |  %s\n  %s"), q.Device, info.Hostname, info.OS, info.Arch, info.Version, m.route, info.ID)
	case "tools":
		m.system(r.Data)
	case "list":
		var jobs []p.Status
		m.jobs = nil
		if json.Unmarshal(r.Data, &jobs) != nil {
			m.print("%s", m.Text("× 无法解析任务列表", "! Invalid task list"))
			return nil
		}
		if len(jobs) == 0 {
			m.print("%s", m.Text("○ 暂无任务或会话", "* No tasks or sessions"))
			return nil
		}
		m.jobs = jobs
		for _, j := range jobs {
			kind := m.Text("任务", "Task")
			if j.SessionID != "" {
				kind = m.Text("会话", "Session")
			}
			m.print("  %s  %s  %s", kind, j.ID(), m.status(j))
		}
		if m.lineMode {
			m.print("%s", m.Text("  /logs <编号> 跟随输出", "  Use /logs <id> to follow output"))
		} else {
			m.print("%s", m.Text("  输入 /logs 后按空格选择任务或会话", "  Type /logs and a space to choose a task or session"))
		}
	case "start":
		if r.Status == nil || !p.ValidID(r.TaskID) {
			m.print("%s", m.Text("× 提交结果不明", "! Result unknown"))
			m.receiptHint(q)
			return nil
		}
		m.print(m.Text("  任务 %s  ·  %s/%s", "  Task %s  |  %s/%s"), r.TaskID, r.Route, r.Mode)
		m.jobs = append(m.jobs, *r.Status)
		if len(m.jobs) > 256 {
			m.jobs = m.jobs[len(m.jobs)-256:]
		}
		if r.State == "start_failed" {
			m.print(m.Text("× %s", "! %s"), m.status(*r.Status))
			return nil
		}
		return m.follow(r.TaskID, 0)
	case "read":
		if !r.Status.ValidRead(q.Call.ID, q.Call.Offset) {
			m.print(m.Text("× 无法核对任务或输出位置，已停止读取 %s", "! Task or offset mismatch. Stopped reading %s"), q.Call.ID)
			return nil
		}
		if r.Gap {
			m.print("%s", m.Text("! 部分输出已从缓存中淘汰", "! Some output has expired from the buffer"))
		}
		var output strings.Builder
		for _, c := range r.Chunks {
			output.Write(c.Data)
		}
		m.appendText(output.String())
		if !r.Done() || r.NextOffset < r.EndOffset {
			return m.follow(q.Call.ID, r.NextOffset)
		}
		for i := range m.jobs {
			if m.jobs[i].ID() == q.Call.ID {
				m.jobs[i].State = r.State
			}
		}
		m.print(m.Text("  └ %s  ·  %s", "  +- %s  |  %s"), m.status(*r.Status), q.Call.ID)
	}
	return nil
}

func (m *model) status(s p.Status) string {
	text := s.State
	if s.ExitCode != nil {
		text += fmt.Sprintf(m.Text(" · exit %d", " | exit %d"), *s.ExitCode)
	}
	if s.Reason != "" {
		text += m.Text(" · ", " | ") + s.Reason
	}
	return text
}

func (m *model) system(data json.RawMessage) {
	var s struct {
		Hostname, OS, Arch string
		CPU                json.RawMessage `json:"cpu_percent"`
		Memory             struct {
			Used  uint64 `json:"used_bytes"`
			Total uint64 `json:"total_bytes"`
		}
		Disk struct{ Used, Total uint64 }
	}
	if json.Unmarshal(data, &s) != nil {
		m.print("%s", m.Text("× 无法解析系统用量", "! Invalid system metrics"))
		return
	}
	cpu := m.Text("不可用", "unavailable")
	var percent *float64
	if json.Unmarshal(s.CPU, &percent) == nil && percent != nil {
		cpu = fmt.Sprintf("%.1f%%", *percent)
	}
	usage := func(used, total uint64) string {
		if total == 0 {
			return m.Text("不可用", "unavailable")
		}
		return fmt.Sprintf("%.1f / %.1f GiB  (%.1f%%)", float64(used)/(1<<30), float64(total)/(1<<30), 100*float64(used)/float64(total))
	}
	m.print(m.Text("● %s  ·  %s/%s\n  CPU     %s\n  内存    %s\n  系统盘  %s", "* %s  |  %s/%s\n  CPU     %s\n  Memory  %s\n  Disk    %s"), s.Hostname, s.OS, s.Arch, cpu, usage(s.Memory.Used, s.Memory.Total), usage(s.Disk.Used, s.Disk.Total))
}
