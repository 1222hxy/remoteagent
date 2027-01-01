package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"remoteagent/internal/cloud"
	"remoteagent/internal/config"
	"remoteagent/internal/credential"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

var hostTokenEnv = map[string]string{
	"workers": "RA_WORKERS_HOST_TOKEN", "webapi": "RA_HOST_TOKEN",
	"lan": "RA_LAN_HOST_TOKEN", "ssh": "RA_SSH_HOST_TOKEN", "mcp": "RA_MCP_HOST_TOKEN",
}

type HostPlan struct {
	Desktop    *cloud.Prompt       `json:"-"`
	Fresh      bool                `json:"-"`
	Quick      bool                `json:"quick,omitempty"`
	Kind       string              `json:"kind"`
	Listen     string              `json:"listen,omitempty"`
	Endpoint   string              `json:"endpoint,omitempty"`
	Name       string              `json:"name,omitempty"`
	Controller string              `json:"controller,omitempty"`
	Ref        string              `json:"credential,omitempty"`
	Token      string              `json:"-"`
	Report     func(string, error) `json:"-"`
}

func (h HostPlan) scope() string {
	return credential.Scope("host", h.Kind, h.Endpoint, h.Controller+h.Name)
}

func (h HostPlan) description() string {
	return strings.TrimSpace(strings.Join([]string{h.Kind, h.Endpoint, h.Name, h.Listen}, " "))
}

func (h HostPlan) valid() bool {
	if h.Listen != "" && !slices.Contains(hostAddresses(), h.Listen) {
		return false
	}
	if h.Kind == "mcp" {
		return h.Controller == "" && h.Listen == "" && config.ValidName(h.Name) && config.ValidateRelayURL(h.Endpoint, true) == nil
	}
	if h.Name != "" || (h.Controller != "" && !identity.ValidID(h.Controller)) {
		return false
	}
	if h.Endpoint == "" {
		return h.Kind == "lan" && h.Listen != "" && h.Controller == ""
	}
	return (config.Route{Kind: h.Kind, Relay: h.Endpoint, TokenEnv: "RA_HOST_TOKEN"}).Validate() == nil
}

func (w wizard) listenAddress() string {
	addresses := hostAddresses()
	labels := []string{w.Text("仅本机测试     ", "Local only    ") + addresses[0]}
	for _, a := range addresses[1:] {
		labels = append(labels, w.Text("局域网         ", "LAN           ")+a)
	}
	labels = append(labels, w.Text("返回", "Back"))
	i := w.choose(w.Text("选择监听地址", "Select listening address"), labels, w.Text("只在可信网络监听。已配对主控拥有当前账户的完整 Shell 权限。", "Use a trusted network. Paired controllers get full shell access as this user."))
	if i < 0 || i >= len(addresses) {
		return ""
	}
	return addresses[i]
}

func (w wizard) hostPlan() (HostPlan, error) {
	t := w.Text
	var h HostPlan
	switch w.choose(t("被控端 / 允许访问", "Host / Allow access"), []string{
		t("自动连接   等待主控，已配对直接上线", "Auto-connect   Pair by code or resume"),
		t("局域网直连   仅本地网络", "Local network only"),
		t("ChatGPT MCP   启用完全控制", "ChatGPT MCP   Enable full remote control"),
		t("高级设置   更换主控、自建中转、SSH", "Advanced   New controller, custom relay, SSH"),
		t("返回", "Back"),
	}, t("自动连接优先局域网，无法直连时使用云端中转。仅授权可信主控。", "Direct LAN first, cloud relay as backup. Authorize trusted devices only.")) {
	case 0:
		return w.desktopPlan(false)
	case 1:
		if addr := w.listenAddress(); addr != "" {
			return HostPlan{Kind: "lan", Listen: addr}, nil
		}
		return h, nil
	case 2:
		return w.quickMCP()
	case 3:
	default:
		return h, nil
	}
	mode := w.choose(t("高级设置", "Advanced"), []string{
		t("生成新的六位码，替换默认主控", "New code, replace default controller"),
		t("Cloudflare Workers 中转", "Cloudflare Workers relay"),
		t("自定义局域网监听地址", "Custom LAN listener"),
		t("自动连接：直连优先，中转备用", "Auto: direct first, relay fallback"),
		"SSH / Web API / LAN relay",
		t("已保存的连接", "Saved connections"),
		t("自定义 MCP 地址和令牌（完全控制）", "Custom MCP URL and token (full control)"),
		t("返回角色选择", "Back"),
	}, t("中转需双方使用同一入口。MCP 可独立连接 ChatGPT。", "Use the same relay on both devices. MCP connects to ChatGPT separately."))
	switch mode {
	case 0:
		return w.desktopPlan(true)
	case 2:
		if addr := w.listenAddress(); addr != "" {
			return HostPlan{Kind: "lan", Listen: addr}, nil
		}
		return h, nil
	case 1:
		h.Kind = "workers"
	case 6:
		h.Kind = "mcp"
	case 3, 4:
		h.Kind = w.relayType()
		if h.Kind == "" {
			return HostPlan{}, nil
		}
		if mode == 3 {
			if h.Kind == "ssh" {
				h.Listen = "127.0.0.1:8942"
			} else {
				h.Listen = w.listenAddress()
			}
			if h.Listen == "" {
				return HostPlan{}, nil
			}
		}
	case 5:
		return w.savedHost()
	default:
		return HostPlan{}, nil
	}
	addr, err := w.endpoint(h.Kind)
	if err != nil || addr == "" {
		return HostPlan{}, err
	}
	h.Endpoint = addr
	if h.Kind == "mcp" {
		h.Name = w.ask(t("设备别名", "Device name"))
		if h.Name == "" {
			return HostPlan{}, nil
		}
	} else {
		var ok bool
		h.Controller, ok, err = w.input(t("主控指纹", "Controller fingerprint"), t("主控端输入 /id 查看。仅有一台已授权主控时可留空。", "Use /id on the controller. Leave blank for a single authorized controller."), visibleText)
		if err != nil || !ok {
			return HostPlan{}, err
		}
	}
	if !h.valid() {
		return HostPlan{}, errors.New(t("设备名、监听地址或主控指纹无效", "Invalid device name, listener or controller fingerprint"))
	}
	env := hostTokenEnv[h.Kind]
	label := t("被控端令牌 (HOST_TOKEN)", "Host token (HOST_TOKEN)")
	if h.Kind == "mcp" {
		label = "MCP_HOST_TOKEN"
	}
	choice := w.choose(label, []string{t("仅本次输入", "Enter for this session only"), t("输入并保存连接和令牌", "Enter and save connection and token"), t("从环境读取", "Read environment") + " " + env, t("取消", "Cancel")}, w.hostNotice(h)+"\n"+w.saveNotice())
	switch choice {
	case 0, 1:
		h.Token, err = w.secret(label)
		if err != nil {
			return HostPlan{}, err
		}
	case 2:
		h.Token = w.hostTokens[env]
		if !p.ValidRelayToken(h.Token) {
			return HostPlan{}, fmt.Errorf("%s: %s", env, t("令牌缺失或无效", "Missing or invalid token"))
		}
	default:
		return HostPlan{}, nil
	}
	if choice == 1 {
		return w.saveHost(h)
	}
	return h, nil
}

func (w wizard) desktopPlan(fresh bool) (HostPlan, error) {
	account, err := w.signIn(false)
	if err != nil || account.Name == "" {
		return HostPlan{}, err
	}
	t := w.Text
	return HostPlan{Kind: "auto", Endpoint: cloud.DesktopURL, Fresh: fresh, Desktop: &cloud.Prompt{Account: account,
		Watch: w.waitScreen(true, account.Name),
		Confirm: func(ctx context.Context, check string) bool {
			w.ctx = ctx
			return w.choose(check+t("    与主控窗口核对", "    Compare on controller"), []string{t("拒绝", "Reject"), t("两端一致，授权此主控", "Codes match, authorize controller")}, t("授权后允许以当前账户执行命令、读写文件，重新启动会自动连接。", "Grants full shell and file access as this user and saves the connection.")+"\n"+w.saveNotice()) == 1
		},
	}}, nil
}

func (w wizard) quickMCP() (HostPlan, error) {
	a, err := w.signIn(false)
	if err != nil || a.Name == "" {
		return HostPlan{}, err
	}
	return HostPlan{Quick: true, Kind: "mcp", Endpoint: a.Endpoint, Name: a.Name, Token: a.Token, Ref: a.Ref}, nil
}

func (w wizard) signIn(fresh bool) (cloud.Account, error) {
	if !fresh {
		a, err := cloud.LoadAccount(w.dir)
		if err == nil || !os.IsNotExist(err) {
			return a, err
		}
	}
	t := w.Text
	note := t("在 ChatGPT 中发送「@RemoteAgent 生成配对码」。每台电脑各用一个码，三分钟内有效。", "Ask @RemoteAgent in ChatGPT for a pairing code. One per computer, valid for three minutes.") + "\n" + t("主控、被控和 MCP 共用这次登录。启动 MCP 前，ChatGPT 不能控制本机。", "All roles share this login. ChatGPT control requires starting MCP.") + "\n" + w.saveNotice()
	var problem string
	for w.ctx.Err() == nil {
		code, ok, err := w.input(t("登录这台电脑    ChatGPT 六位登录码", "Sign in    Six-digit ChatGPT code"), problem+note, shortCode)
		if err != nil || !ok || code == "" {
			return cloud.Account{}, err
		}
		var a cloud.Account
		err = w.progress(t("正在登录…", "Signing in..."), func(ctx context.Context) error {
			var e error
			a, e = cloud.Login(ctx, w.dir, code)
			return e
		})
		if errors.Is(err, cloud.ErrPairCode) {
			problem = t("登录码无效或已过期，请重新获取。\n", "Invalid or expired login code. Request a new one.\n")
			continue
		}
		return a, err
	}
	return cloud.Account{}, w.ctx.Err()
}

func (w wizard) saveHost(h HostPlan) (HostPlan, error) {
	ref, err := credential.Save(w.dir, h.scope(), h.Token)
	if err != nil {
		return HostPlan{}, err
	}
	h.Ref = ref
	if err = store.Save(w.profilePath(h), h); err != nil {
		_ = credential.Remove(w.dir, h.Ref)
		return HostPlan{}, err
	}
	return h, nil
}

func (w wizard) profilePath(h HostPlan) string {
	if h.Quick {
		return filepath.Join(w.dir, "host-quick-mcp.json")
	}
	return filepath.Join(w.dir, "host-"+h.Ref+".json")
}

func (w wizard) savedHost() (HostPlan, error) {
	t := w.Text
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return HostPlan{}, err
	}
	var plans []HostPlan
	var labels []string
	for _, entry := range entries {
		ref := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), "host-"), ".json")
		if entry.Name() != "host-quick-mcp.json" && (!credential.Saved(ref) || entry.Name() != "host-"+ref+".json") {
			continue
		}
		var h HostPlan
		path := filepath.Join(w.dir, entry.Name())
		if store.Load(path, &h) != nil || !credential.Saved(h.Ref) || w.profilePath(h) != path {
			continue
		}
		plans = append(plans, h)
		label := plain(h.description())
		if h.Quick {
			label = t("自动连接 ", "Auto-connect ") + label
		}
		labels = append(labels, label)
	}
	if len(plans) == 0 {
		return HostPlan{}, errors.New(t("暂无已保存连接，请先配置一个入口。", "No saved connections. Set up an endpoint first."))
	}
	labels = append(labels, t("返回", "Back"))
	i := w.choose(t("已保存的连接", "Saved connections"), labels, "")
	if i < 0 || i >= len(plans) {
		return HostPlan{}, nil
	}
	h := plans[i]
	switch w.choose(t("连接管理", "Connection settings"), []string{t("使用此连接", "Use connection"), t("删除连接及令牌", "Delete connection and token"), t("返回", "Back")}, w.hostNotice(h)) {
	case 0:
		if !h.valid() {
			return HostPlan{}, errors.New(t("地址或配置已失效，请重新配置", "Address or settings no longer valid. Set up a new connection."))
		}
		h.Token = credential.Load(w.dir, h.scope(), h.Ref)
		if !p.ValidRelayToken(h.Token) {
			return HostPlan{}, errors.New(t("无法读取已保存的令牌", "Cannot read saved token"))
		}
		return h, nil
	case 1:
		if w.choose(t("确认删除？", "Confirm deletion?"), []string{t("取消", "Cancel"), t("删除", "Delete")}, h.description()) == 1 {
			if err := credential.Remove(w.dir, h.Ref); err != nil {
				return HostPlan{}, err
			}
			return HostPlan{}, os.Remove(w.profilePath(h))
		}
	}
	return HostPlan{}, nil
}

func (w wizard) hostNotice(h HostPlan) string {
	if h.Kind == "mcp" {
		return h.description() + "\n" + w.Text("完全控制：受信 Worker 可用本账户执行命令、截图和读写文件。", "Full control: the Worker can run commands, capture screens and read/write files as this user.")
	}
	return h.description() + "\n" + h.Controller + "\n" + w.Text("已配对主控拥有当前账户的完整 Shell 权限。", "Paired controllers have full shell access as this user.")
}
