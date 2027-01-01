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

func (w wizard) pairSignedIn(send sender, choice deviceChoice) (string, string) {
	t := w.Text
	name, code := choice.name, choice.code
	if choice.action == "code" {
		fmt.Println(t("请使用被控窗口的连接码。ChatGPT 登录码仅在首页 5 使用。", "Use the host window's code. ChatGPT sign-in codes belong under 5 on the home screen."))
		fmt.Print(t("6 位连接码（输入不回显，回车取消） > ", "Host code (hidden, blank to cancel) > "))
		raw, e := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if e != nil || len(raw) == 0 {
			return "", ""
		}
		code = strings.TrimSpace(string(raw))
	}
	res := cloud.ConnectDesktop(w.ctx, w.dir, name, code, cloud.Send(send), w.waitScreen(false, ""))
	if res.Error != nil {
		return "", w.pairProblem(res.Error.Message)
	}
	return res.Device, t("已配对 ", "Paired with ") + res.Device
}

// Keep manual secrets outside the command editor and command history.
func (w wizard) pairManual(send sender) (string, string) {
	t := w.Text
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
		return "", t("请重新选择「手动连接」，粘贴被控端显示的完整配对码。", "Choose Manual and paste the complete host pairing code.")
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
