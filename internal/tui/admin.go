package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"remoteagent/internal/host"
	"time"
)

type adminConsole struct {
	seq              uint64
	busy, submitting bool
	notices          map[uint64]string
}

type adminDecision struct {
	seq      uint64
	command  string
	approved bool
}

type adminOpened struct{ message string }

func freshProposal(a host.Activity, now time.Time) bool {
	return a.Tool == "request_admin_pwsh" && a.Failure == "" && a.Detail != "" && !a.Ended.IsZero() && now.Before(a.Ended.Add(2*time.Minute))
}

func (m *livePanel) canOpenAdmin(a host.Activity) bool {
	_, handled := m.admin.notices[a.Seq]
	return freshProposal(a, m.now) && m.online && !m.hide && m.tab == tabOverview && !m.admin.busy && !handled
}

func (m *livePanel) reviewAdmin(a host.Activity) tea.Cmd {
	m.focus = a.Seq
	if m.admin.notices == nil {
		m.admin.notices = map[uint64]string{}
	}
	m.admin.seq, m.admin.busy = a.Seq, true
	m.admin.notices[a.Seq] = m.Text("请在本机核对后批准或拒绝。", "Review and approve or decline on this PC.")
	lang := m.Language
	return func() tea.Msg { return adminDecision{a.Seq, a.Detail, confirmLocalAdmin(lang, a.Detail)} }
}

func (m *livePanel) afterReview(d adminDecision) tea.Cmd {
	if !m.admin.busy || m.admin.submitting || m.admin.seq != d.seq {
		return nil
	}
	if !d.approved {
		m.finishAdmin(m.Text("已拒绝，命令未执行。", "Declined. Nothing ran."))
		return nil
	}
	_, online := m.connection()
	if online && m.online && !m.hide && !m.confirm && m.tab == tabOverview && m.focus == d.seq {
		for _, a := range m.read() {
			if a.Seq == d.seq && a.Detail == d.command && freshProposal(a, time.Now()) && freshProposal(a, m.now) {
				m.admin.submitting = true
				m.admin.notices[d.seq] = m.Text("请在本机确认或取消 Windows UAC。", "Confirm or cancel Windows UAC on this PC.")
				lang := m.Language
				return func() tea.Msg { return openLocalAdmin(lang, d.command) }
			}
		}
	}
	m.finishAdmin(m.Text("请求已过期或状态已变化，未执行。", "Expired or state changed. Nothing ran."))
	return nil
}

func (m *livePanel) finishAdmin(message string) {
	if m.admin.busy {
		m.admin.notices[m.admin.seq] = message
	}
	m.admin.busy, m.admin.submitting = false, false
}

func (m *livePanel) adminHint(a host.Activity) string {
	if notice, ok := m.admin.notices[a.Seq]; ok {
		return notice
	}
	if m.canOpenAdmin(a) {
		return m.Text("按 A 核对并批准，确认 Windows UAC 后自动执行一次。", "Press A to review and approve. Runs once after Windows UAC approval.")
	}
	return m.Text("暂不可审核，请检查连接和两分钟有效期。", "Review unavailable. Check connection and two-minute expiry.")
}
