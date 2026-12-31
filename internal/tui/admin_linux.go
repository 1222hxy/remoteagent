package tui

func openLocalAdmin(l Language) adminOpened {
	return adminOpened{l.Text("此功能仅支持 Windows。", "Windows only.")}
}
