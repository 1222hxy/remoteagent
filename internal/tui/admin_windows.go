package tui

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
)

// This dialog is only entered by pressing A on the local activity panel.
// Do not accept approval via MCP, task input or a default Enter key.
func confirmLocalAdmin(l Language, command string) bool {
	ptr := windows.StringToUTF16Ptr
	body := l.Text("是否允许以下命令以管理员身份执行一次？请核对全部内容。若不确定，请选「否」。", "Run this command once as administrator? Check all of it. Choose No if unsure.") + "\r\n\r\n" + command
	const idYes = 6
	choice, err := windows.MessageBox(0, ptr(body), ptr(l.Text("RemoteAgent · 本机管理员审核", "RemoteAgent · Local administrator review")), windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND)
	return err == nil && choice == idYes
}

func localPowerShell() string {
	var candidates []string
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0); err == nil && dir != "" {
		candidates = append(candidates, filepath.Join(dir, "PowerShell", "7", "pwsh.exe"))
	}
	if dir, err := windows.GetSystemDirectory(); err == nil && dir != "" {
		candidates = append(candidates, filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"))
	}
	for _, exe := range candidates {
		if info, err := os.Lstat(exe); err == nil && info.Mode().IsRegular() {
			return exe
		}
	}
	return ""
}

func approvedArgs(command string) string {
	return "-NoLogo -NoProfile -NonInteractive -Command " + windows.EscapeArg(command)
}

// The system owns UAC. Launch an independent visible process with no remote
// input or output handle. A successful launch says nothing about its exit code.
func openLocalAdmin(l Language, command string) adminOpened {
	t := l.Text
	exe := localPowerShell()
	if exe == "" {
		return adminOpened{t("未找到系统安装的 PowerShell，未执行。", "System PowerShell unavailable. Nothing ran.")}
	}
	ptr := windows.StringToUTF16Ptr
	err := windows.ShellExecute(0, ptr("runas"), ptr(exe), ptr(approvedArgs(command)), ptr(filepath.Dir(exe)), windows.SW_SHOWNORMAL)
	if err == windows.ERROR_CANCELLED {
		return adminOpened{t("已取消 UAC，未执行。", "UAC cancelled. Nothing ran.")}
	}
	if err != nil {
		return adminOpened{t("管理员 PowerShell 启动失败。", "Failed to launch administrator PowerShell.")}
	}
	return adminOpened{t("已提交至管理员 PowerShell，执行结果请在本机核实。", "Submitted to administrator PowerShell. Verify the result locally.")}
}
