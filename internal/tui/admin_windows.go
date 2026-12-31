package tui

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Only the local keyboard can request this independent console. Never pass
// remote text, a working directory from the request, or a task input handle.
func openLocalAdmin(l Language) adminOpened {
	t := l.Text
	manual := adminOpened{t("请从开始菜单手动以管理员身份打开 PowerShell 7，并确认 UAC。", "Open PowerShell 7 as administrator from Start and confirm UAC.")}
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil || dir == "" || windows.GetCurrentProcessToken().IsElevated() {
		return manual
	}
	exe := filepath.Join(dir, "PowerShell", "7", "pwsh.exe")
	if info, err := os.Lstat(exe); err != nil || !info.Mode().IsRegular() {
		return manual
	}
	ptr := windows.StringToUTF16Ptr
	err = windows.ShellExecute(0, ptr("runas"), ptr(exe), ptr("-NoLogo -NoProfile"), ptr(filepath.Dir(exe)), windows.SW_SHOWNORMAL)
	if err == windows.ERROR_CANCELLED {
		return adminOpened{t("已取消 UAC。未提交命令。", "UAC cancelled. No command submitted.")}
	}
	if err != nil {
		return manual
	}
	return adminOpened{t("已请求打开独立窗口，请在本机核对并执行。", "Console requested. Review and run the command locally.")}
}
