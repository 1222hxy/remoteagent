package tui

func confirmLocalAdmin(Language, string) bool { return false }

func openLocalAdmin(l Language, command string) adminOpened {
	return adminOpened{l.Text("此功能仅支持 Windows。", "Windows only.")}
}
