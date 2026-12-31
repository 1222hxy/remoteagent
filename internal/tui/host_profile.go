package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/term"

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
	mode := w.choose(t("被控端 / 连接方式", "Host / Connection"), []string{
		t("局域网直连", "Direct LAN"),
		t("Cloudflare Workers 中转", "Cloudflare Workers relay"),
		t("ChatGPT MCP  六位码配对 / 自动连接（完全控制）", "ChatGPT MCP  6-digit code / auto-connect (full control)"),
		t("自动连接：直连优先，中转备用", "Auto: direct first, relay fallback"),
		"SSH / Web API / LAN relay",
		t("已保存的连接", "Saved connections"),
		t("自定义 MCP 地址和令牌（完全控制）", "Custom MCP URL and token (full control)"),
		t("返回角色选择", "Back"),
	}, t("中转需双方使用同一入口。MCP 可独立连接 ChatGPT。", "Use the same relay on both devices. MCP connects to ChatGPT separately."))
	switch mode {
	case 0:
		if addr := w.listenAddress(); addr != "" {
			return HostPlan{Kind: "lan", Listen: addr}, nil
		}
		return h, nil
	case 1:
		h.Kind = "workers"
	case 2:
		return w.quickMCP()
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
		h.Name = ask(t("设备别名", "Device name"))
		if h.Name == "" {
			return HostPlan{}, nil
		}
	} else {
		h.Controller = ask(t("主控指纹（主控端 /id，仅有一台已授权主控可留空）", "Controller fingerprint (/id). Blank only for one approved controller"))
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

func (w wizard) quickMCP() (HostPlan, error) {
	t := w.Text
	h := HostPlan{Quick: true, Kind: "mcp", Endpoint: strings.TrimSuffix(cloud.DefaultMCP, "/mcp")}
	var saved HostPlan
	if err := store.Load(w.profilePath(h), &saved); err == nil {
		if saved.Quick && saved.Kind == h.Kind && saved.Endpoint == h.Endpoint && saved.valid() && credential.Saved(saved.Ref) {
			saved.Token = credential.Load(w.dir, saved.scope(), saved.Ref)
			if p.ValidRelayToken(saved.Token) {
				return saved, nil
			}
		}
		return HostPlan{}, errors.New(t("无法读取凭据，请在已保存的连接中删除后重新配对", "Remove the invalid entry from Saved connections and pair again."))
	} else if !os.IsNotExist(err) {
		return HostPlan{}, err
	}
	fmt.Println(cloud.DefaultMCP)
	fmt.Println(t("在 ChatGPT 中发送「@RemoteAgent 生成配对码」。仅输入自己账号生成的码。", "Ask @RemoteAgent in ChatGPT for a pairing code. Use only your own account."))
	fmt.Println(t("输入后允许远程执行命令、截图和读写文件，并保存设备凭据。", "Pairing grants full control (commands, screenshots and files) and saves a device key."))
	fmt.Println(w.saveNotice())
	for w.ctx.Err() == nil {
		fmt.Print(t("6 位授权码（不回显，回车取消） > ", "6-digit code (hidden, blank to cancel) > "))
		raw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil || len(raw) == 0 {
			return HostPlan{}, err
		}
		h.Name, h.Token, err = cloud.Enroll(w.ctx, strings.TrimSpace(string(raw)))
		if errors.Is(err, cloud.ErrPairCode) {
			fmt.Println(t("授权码无效或已过期，请重试或生成新码。", "Invalid or expired code. Try again or request a new code."))
			continue
		}
		if err != nil {
			return HostPlan{}, err
		}
		return w.saveHost(h)
	}
	return HostPlan{}, w.ctx.Err()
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
