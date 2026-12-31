package tui

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"remoteagent/internal/host"
	"remoteagent/internal/transport"
)

// The host runs in the foreground and is owned by this role selection.
type HostRunner func(context.Context, HostPlan, func(HostInfo)) error
type HostInfo struct {
	Latency              func() time.Duration
	Activity             host.ActivitySource
	Address, Fingerprint string
	Issue                func() (string, error)
	Peers                func() []string
}

func hostAddresses() []string {
	result := []string{"127.0.0.1:8942"}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ip, _, err := net.ParseCIDR(a.String())
		if err == nil && ip.To4() != nil && ip.IsPrivate() {
			result = append(result, net.JoinHostPort(ip.String(), "8942"))
		}
	}
	slices.Sort(result[1:])
	return slices.Compact(result)
}

func (w wizard) hostConsole(start HostRunner) error {
	plan, err := w.hostPlan()
	if err != nil || plan.Kind == "" {
		return err
	}
	parent := w.ctx
	t := w.Text
	state := t("正在连接", "Connecting")
	var mu sync.RWMutex
	var online bool
	plan.Report = func(kind string, e error) {
		mu.Lock()
		defer mu.Unlock()
		online = e == nil
		switch {
		case transport.Rejected(e):
			state = t("令牌被拒绝，已停止重试", "Token rejected. Retries stopped.")
		case e != nil:
			state = t("正在重连", "Reconnecting")
			switch {
			case strings.Contains(e.Error(), "HTTP 409"):
				state += t(" | 名称已在线，请换一个设备名", " | Device name already online")
			case strings.Contains(e.Error(), "HTTP 401"), strings.Contains(e.Error(), "HTTP 403"):
				if plan.Quick {
					state += t(" | 授权失效，请在已保存的连接中删除后重新配对", " | Remove the entry in Saved connections and pair again")
				} else {
					state += t(" | 请检查令牌", " | Check your token")
				}
			}
		case kind == "mcp":
			state = t("已连接", "Online")
		default:
			state = t("中转已接受连接", "Relay accepted connection")
		}
	}
	details := func() string {
		if plan.Endpoint == "" {
			return ""
		}
		mu.RLock()
		defer mu.RUnlock()
		s := plan.Kind + " | " + plan.Endpoint + " | " + state + "\n"
		if plan.Kind == "mcp" {
			s += plan.Name + " | " + t("完全控制", "Full control") + "\nChatGPT: " + strings.TrimSuffix(plan.Endpoint, "/") + "/mcp\n"
		}
		return s
	}
	ctx, cancel := context.WithCancel(parent)
	ready := make(chan HostInfo, 1)
	ended := make(chan error, 1)
	go func() {
		ended <- start(ctx, plan, func(info HostInfo) { ready <- info })
		cancel()
	}()
	defer cancel()
	select {
	case err := <-ended:
		return err
	case info := <-ready:
		if plan.Kind == "mcp" && info.Activity != nil {
			live := newLivePanel(w.Language, plan.Name, plan.Endpoint, info.Activity, func() (string, bool) {
				mu.RLock()
				defer mu.RUnlock()
				return state, online
			})
			live.latency = info.Latency
			live.updates = w.updates
			if w.simple {
				stopLog := live.printChanges(ctx)
				err = hostPanel(ctx, w.Language, true, info, plan.Kind, details)
				stopLog()
			} else {
				err = live.run(ctx)
			}
		} else {
			err = hostPanel(ctx, w.Language, w.simple, info, plan.Kind, details)
		}
		external := ctx.Err() != nil
		cancel()
		stopped := <-ended
		if stopped != nil || external {
			return stopped
		}
		return err
	}
}

func hostPanel(ctx context.Context, lang Language, simple bool, info HostInfo, kind string, details func() string) error {
	t := lang.Text
	if info.Address == "" {
		info.Address = kind
	}
	title := t("被控端运行中  |  ", "Host running  |  ") + info.Address
	for ctx.Err() == nil {
		panel := &picker{title: title, labels: []string{
			t("生成一次性配对码", "Generate a one-time pairing code"),
			t("查看已授权的主控", "Show authorized controllers"),
			t("停止被控端并返回", "Stop host and go back"),
		}, refresh: func() string {
			return details() + fmt.Sprintf(t("当前设备指纹\n%s\n已授权 %d 台主控。配对授予当前账户的完整 Shell 权限。", "Host fingerprint\n%s\n%d authorized. Pairing grants full shell access as this user."), info.Fingerprint, len(info.Peers()))
		}}
		if kind == "mcp" {
			panel.labels = []string{t("停止 MCP 并返回", "Stop MCP and go back")}
			panel.refresh = details
		}
		action, err := panel.run(ctx, simple)
		if kind == "mcp" {
			action = 2
		}
		if err != nil || ctx.Err() != nil {
			return err
		}
		switch action {
		case 0:
			code, e := info.Issue()
			if e != nil {
				return e
			}
			note := t("仅交给可信主控，有效期 10 分钟。主控端选择 /pair。\n", "Share only with a trusted controller. Valid for 10 minutes. Use /pair.\n") + code
			_, err = menu(ctx, simple, title, []string{t("返回", "Back")}, note)
		case 1:
			note := strings.Join(info.Peers(), "\n")
			if note == "" {
				note = t("尚未授权主控。", "No authorized controllers.")
			}
			_, err = menu(ctx, simple, title, []string{t("返回", "Back")}, note)
		default:
			var choice int
			choice, err = menu(ctx, simple, t("停止将结束本机受管任务和会话", "Stopping ends managed tasks and sessions"), []string{
				t("继续运行", "Keep running"), t("确认停止并返回", "Stop and go back"),
			}, "")
			if choice == 1 {
				return nil
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}
