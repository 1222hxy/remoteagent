package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"golang.org/x/term"

	"remoteagent/internal/config"
	"remoteagent/internal/credential"
	p "remoteagent/internal/protocol"
)

// Selection and text prompts are shared by both roles. Secrets are always
// read outside the editor, which also keeps them out of command recall.
type wizard struct {
	Language
	ctx        context.Context
	dir        string
	simple     bool
	hostTokens map[string]string
	updates    *updateCenter
}

func (w wizard) choose(title string, labels []string, note string) int {
	i, err := menu(w.ctx, w.simple, title, labels, note)
	if err != nil {
		return -1
	}
	return i
}

func ask(prompt string) string {
	fmt.Print(prompt + " > ")
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() {
		return ""
	}
	return strings.TrimSpace(input.Text())
}

func (w wizard) saveNotice() string {
	if runtime.GOOS == "windows" {
		return w.Text("令牌使用当前 Windows 用户的 DPAPI 加密保存。", "Tokens are encrypted with Windows DPAPI for this user.")
	}
	return w.Text("Linux 将明文令牌单独保存在私有目录中（文件权限 0600）。", "Linux stores the token unencrypted in a private directory (mode 0600).")
}

func (w wizard) secret(label string) (string, error) {
	fmt.Print(label + w.Text("（输入不回显） > ", " (hidden) > "))
	raw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if !p.ValidRelayToken(token) {
		return "", errors.New(w.Text("令牌无效，需 32 到 4096 字节的 Bearer 令牌。", "Invalid bearer token. Expected 32 to 4096 bytes."))
	}
	return token, nil
}

func (w wizard) relayType() string {
	i := w.choose(w.Text("中转服务", "Relay service"), []string{"Cloudflare Workers", "Web API", "SSH", "LAN relay", w.Text("返回", "Back")}, "")
	if i < 0 || i >= 4 {
		return ""
	}
	return []string{"workers", "webapi", "ssh", "lan"}[i]
}

func (w wizard) endpoint(kind string) (string, error) {
	label := w.Text("HTTPS 根地址", "HTTPS base URL")
	if kind == "ssh" {
		label = w.Text("SSH 中转别名", "SSH relay alias") + " (ssh://relay)"
	}
	addr := ask(kind + " | " + label)
	if addr == "" {
		return "", nil
	}
	if kind == "mcp" {
		addr = strings.TrimSuffix(strings.TrimSuffix(addr, "/"), "/mcp")
	}
	if kind == "ssh" {
		if _, ok := config.SSHAlias(addr); ok {
			return addr, nil
		}
	} else if addr != "" && config.ValidateRelayURL(addr, kind != "workers") == nil {
		return addr, nil
	}
	return "", errors.New(w.Text("地址无效。请检查 HTTPS 根地址或 ssh://别名。", "Invalid endpoint. Check the HTTPS base URL or ssh://alias."))
}

// For the controller, private token references can be resolved immediately
// by an already-running manager. Environment references use its own environment.
func (w wizard) controllerToken(r *config.Route, pin string) error {
	t := w.Text
	switch w.choose(t("主控端凭据", "Controller credential"), []string{
		t("输入并保存主控令牌", "Enter and save controller token"),
		t("使用管理进程的环境变量", "Use manager environment variable"),
		t("取消", "Cancel"),
	}, w.saveNotice()) {
	case 0:
		token, err := w.secret(t("主控令牌", "Controller token") + " (ACCESS_TOKEN)")
		if err != nil {
			return err
		}
		r.TokenEnv, err = credential.Save(w.dir, credential.Scope("controller", r.Kind, r.Relay, pin), token)
		return err
	case 1:
		ref := ask(t("变量名，如 RA_BOX_API", "Variable name, e.g. RA_BOX_API"))
		if ref == "" || credential.Saved(ref) {
			return errors.New(t("无效变量名", "Invalid variable name"))
		}
		r.TokenEnv = ref
		if err := r.Validate(); err != nil {
			return errors.New(t("令牌变量名需以 RA_ 开头", "Use an RA_ environment variable name"))
		}
		return nil
	default:
		return errors.New(t("已取消", "Canceled"))
	}
}

func (w wizard) controllerRoute() (config.Route, error) {
	t := w.Text
	var r config.Route
	mode := w.choose(t("主控端 / 连接方式", "Controller / Connection"), []string{
		t("局域网直连", "Direct LAN"),
		t("Cloudflare Workers 中转", "Cloudflare Workers relay"),
		t("自动连接：直连优先，中转备用", "Auto: direct first, relay fallback"),
		t("SSH 直连", "Direct SSH"),
		t("SSH 中转", "SSH relay"),
		"Web API",
		"LAN relay",
		t("返回", "Back"),
	}, t("连接 ChatGPT 请在被控端选择 MCP。", "For ChatGPT, select MCP on the host."))
	switch mode {
	case 0:
		r.Kind = "lan"
	case 1:
		r.Kind = "workers"
	case 2:
		r.Kind = w.relayType()
	case 3, 4:
		r.Kind = "ssh"
	case 5:
		r.Kind = "webapi"
	case 6:
		r.Kind = "lan"
	}
	if r.Kind == "" {
		return config.Route{}, nil
	}
	if mode == 0 || mode == 2 || mode == 3 {
		prompt := t("被控端地址 IP:端口", "Host address IP:port")
		if r.Kind == "ssh" {
			prompt = t("目标机 SSH 别名", "Host SSH alias") + " (ssh://target)"
		}
		r.Address = ask(prompt)
		if r.Address == "" {
			return config.Route{}, nil
		}
	}
	if mode != 0 && mode != 3 {
		endpoint, err := w.endpoint(r.Kind)
		if err != nil || endpoint == "" {
			return config.Route{}, err
		}
		r.Relay = endpoint
		r.TokenEnv = "RA_PENDING"
	}
	if r.Validate() != nil {
		return config.Route{}, errors.New(t("通道地址无效", "Invalid route address"))
	}
	return r, nil
}

func describeRoute(r config.Route) string {
	return strings.TrimSpace(strings.Join([]string{r.Kind, r.Address, r.Relay}, "  "))
}
