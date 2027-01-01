package tui

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"remoteagent/internal/cloud"
	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/credential"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
)

func (w wizard) pairSignedIn(send sender, mode int) (string, string) {
	t := w.Text
	a, err := w.signIn(false)
	if err != nil {
		return "", err.Error()
	}
	if a.Name == "" {
		return "", ""
	}
	var code, name string
	if mode == 0 {
		hosts, e := cloud.Waiting(w.ctx, w.dir)
		if e != nil {
			return "", e.Error()
		}
		if len(hosts) == 0 {
			return "", t("暂无等待连接的设备，请在被控端选择自动连接。", "No hosts waiting. Start Auto-connect on the host.")
		}
		var labels []string
		for _, h := range hosts {
			labels = append(labels, h.Name)
		}
		i := w.choose(t("选择我的设备", "Select my device"), append(labels, t("返回", "Back")), a.Name)
		if i < 0 || i >= len(hosts) {
			return "", ""
		}
		name, code = hosts[i].Name, hosts[i].Code
	} else {
		fmt.Print(t("被控端连接码（不回显） > ", "Host code (hidden) > "))
		raw, e := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if e != nil || len(raw) == 0 {
			return "", ""
		}
		code = strings.TrimSpace(string(raw))
		name = ask(t("本地设备别名", "Local alias"))
		if name == "" {
			return "", ""
		}
	}
	res := cloud.PairDesktop(w.ctx, w.dir, name, code, cloud.Send(send), func(check string) {
		fmt.Println(t("在被控端核对此校验串并确认授权  ", "Confirm this check on the host  ") + check)
	})
	if res.Error != nil {
		return "", res.Error.Message
	}
	return res.Device, t("已配对 ", "Paired with ") + res.Device
}

// Read the code outside the command editor so it never enters input history,
// the transcript, command arguments or a shell.
func (w wizard) pairDevice(send sender) (string, string) {
	t := w.Text
	mode := w.choose(t("添加设备", "Add device"), []string{
		t("我的设备   直连优先，云端备用", "My devices   Direct first, relay fallback"),
		t("输入被控端连接码", "Enter a host connection code"),
		t("局域网或自建中转   无需云登录", "LAN or private relay   No cloud login"),
		t("返回", "Back"),
	}, t("在被控端选择自动连接。首次登录时每台电脑各用一个 ChatGPT 授权码。", "Select Auto-connect on the host. Use a separate ChatGPT login code per computer."))
	switch mode {
	case 0, 1:
		return w.pairSignedIn(send, mode)
	case 2:
	default:
		return "", ""
	}
	route, err := w.controllerRoute()
	if err != nil {
		return "", err.Error()
	}
	if route.Kind == "" {
		return "", ""
	}
	fmt.Println(t("配对新设备 | 留空返回", "Pair a device | Leave blank to cancel"))
	if route.Relay != "" {
		fmt.Println(t("请在被控端配置相同中转，主控指纹：", "Use the same relay on the host. Controller fingerprint:"))
		res := send(w.ctx, control.Command{Action: "id"})
		if res.Error != nil {
			return "", w.fault(res.Error)
		}
		fmt.Println(strings.Trim(string(res.Data), "\""))
	}
	name := ask(t("设备别名 (如 build-box)", "Device alias (e.g. build-box)"))
	if name == "" {
		return "", ""
	}
	if !config.ValidName(name) {
		return "", t("设备别名无效", "Invalid device alias")
	}
	fmt.Print(t("粘贴完整配对码 (不回显) > ", "Paste the complete pairing code (hidden) > "))
	// A narrow console may insert line breaks when copying the displayed code.
	var code string
	for {
		raw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil || len(raw) == 0 {
			return "", ""
		}
		code += strings.Join(strings.Fields(string(raw)), "")
		if !strings.HasPrefix(code, "RA1.") || len(code) >= len("RA1.")+64+1+32 {
			break
		}
		fmt.Print(t("请继续粘贴剩余部分，留空取消 > ", "Paste the rest of the code or leave blank to cancel > "))
	}
	pin, _, err := identity.ParseCode(code)
	if err != nil {
		return "", t("配对码格式无效，请用 /pair 重试。", "Invalid code. Try /pair again.")
	}
	fmt.Printf("%s  |  %s\n%s\n", name, plain(describeRoute(route)), pin)
	if !strings.EqualFold(ask(t("核对指纹后确认配对 [y/N]", "Verify the fingerprint and pair [y/N]")), "y") {
		return "", ""
	}
	if route.Relay != "" {
		if err = w.controllerToken(&route, pin); err != nil {
			return "", err.Error()
		}
	}
	res := send(w.ctx, control.Command{Action: "pair", Device: name, Value: code, Route: route})
	if res.Error != nil {
		if res.Error.Code != p.Unreachable {
			_ = credential.Remove(w.dir, route.TokenEnv)
		}
		return "", w.fault(res.Error)
	}
	return name, t("已配对 ", "Paired with ") + name
}
