package tui

import (
	"strings"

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
		var ok bool
		var err error
		code, ok, err = w.input(t("连接设备    六位连接码", "Connect    Six-digit host code"), t("输入被控窗口显示的数字。ChatGPT 登录码仅在首页 5 使用。", "Use the code shown on the host. ChatGPT codes are for sign-in under 5."), shortCode)
		if err != nil {
			return "", err.Error()
		}
		if !ok || code == "" {
			return "", ""
		}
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
	note := plain(describeRoute(route))
	if route.Relay != "" {
		res := send(w.ctx, control.Command{Action: "id"})
		if res.Error != nil {
			return "", w.fault(res.Error)
		}
		note += "\n" + t("请在被控端配置相同中转。主控指纹", "Use the same relay on the host. Controller fingerprint") + "\n" + strings.Trim(string(res.Data), "\"")
	}
	name, _, e := w.input(t("设备别名 (如 build-box)", "Device alias (e.g. build-box)"), note, visibleText)
	if e != nil {
		return "", e.Error()
	}
	if name == "" {
		return "", ""
	}
	if !config.ValidName(name) {
		return "", t("设备别名无效", "Invalid device alias")
	}
	code, ok, e := w.input(t("粘贴完整配对码", "Paste the complete pairing code"), note, longCode)
	if e != nil {
		return "", e.Error()
	}
	if !ok || code == "" {
		return "", ""
	}
	pin, _, err := identity.ParseCode(code)
	if err != nil {
		return "", t("请重新选择「手动连接」，粘贴被控端显示的完整配对码。", "Choose Manual and paste the complete host pairing code.")
	}
	if w.choose(t("核对被控端指纹", "Verify the host fingerprint"), []string{t("取消", "Cancel"), t("指纹一致，确认配对", "Fingerprints match, pair")}, name+"  |  "+plain(describeRoute(route))+"\n"+pin) != 1 {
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
