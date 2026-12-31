package tui

import (
	"time"

	"remoteagent/internal/host"
)

type adminConsole struct {
	seq    uint64
	busy   bool
	notice string
}

type adminOpened struct{ message string }

func (m *livePanel) canOpenAdmin(a host.Activity) bool {
	return a.Tool == "request_admin_pwsh" && a.Failure == "" && !a.Ended.IsZero() &&
		m.online && !m.hide && m.tab == tabOverview && !m.admin.busy &&
		m.admin.seq != a.Seq && m.now.Sub(a.Ended) < 2*time.Minute
}

func (m *livePanel) adminHint(a host.Activity) string {
	t := m.Text
	if m.admin.seq == a.Seq {
		if m.admin.busy {
			return t("请在本机手动确认或取消 UAC。", "Approve or cancel UAC on this PC.")
		}
		return m.admin.notice
	}
	if m.canOpenAdmin(a) {
		return t("按 A 打开空白 pwsh，手动确认 UAC。请核对后自行执行。", "A opens a blank pwsh. Confirm UAC and run only after local review.")
	}
	return t("请在本机手动打开管理员 pwsh 并确认 UAC。", "Open pwsh as administrator locally and confirm UAC.")
}
