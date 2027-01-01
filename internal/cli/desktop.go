package cli

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
	"remoteagent/internal/cloud"
	"remoteagent/internal/config"
	"remoteagent/internal/host"
)

// Pick a private address on a live physical network. Avoid publishing a
// wildcard listener or letting a VM-only network outrank a real LAN.
func localLAN() string {
	nics, _ := net.Interfaces()
	var best string
	score := -1
	for _, nic := range nics {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(nic.Name)
		skip := false
		for _, prefix := range []string{"vethernet", "vmware", "vbox", "docker", "br-", "virbr", "veth", "tun", "tailscale", "mihomo", "zt", "wg"} {
			if strings.HasPrefix(name, prefix) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		rank := 0
		for _, prefix := range []string{"eth", "en", "wl", "wi-fi", "以太网"} {
			if strings.HasPrefix(name, prefix) {
				rank = 1
				break
			}
		}
		addrs, _ := nic.Addrs()
		for _, a := range addrs {
			if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && ip.IP.IsPrivate() && rank > score {
				best = net.JoinHostPort(ip.IP.String(), "8942")
				score = rank
			}
		}
	}
	return best
}

func watchLAN(ctx context.Context, engine *host.Engine, report func(string, error)) func() {
	var current atomic.Value
	current.Store("")
	engine.LAN = func() string { return current.Load().(string) }
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		var stop func()
		defer func() {
			if stop != nil {
				stop()
			}
		}()
		for {
			addr := localLAN()
			if addr != engine.LAN() {
				if stop != nil {
					stop()
					stop = nil
				}
				current.Store("")
				if addr != "" {
					listener, err := net.Listen("tcp4", addr)
					if err == nil {
						current.Store(addr)
						child, end := context.WithCancel(ctx)
						finished := make(chan struct{})
						go func() { defer close(finished); _ = engine.Serve(child, listener) }()
						stop = func() { end(); <-finished }
					}
					if report != nil {
						report("lan", err)
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}

func autoHost(s *Settings) *cobra.Command {
	var fresh bool
	cmd := &cobra.Command{Use: "auto", Short: "用六位码配对或恢复连接，优先局域网，自动中转", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		dir, e := config.Directory(s.Home, "host")
		if e != nil {
			return e
		}
		cfg, e := config.LoadHost(dir, s.Config)
		if e != nil {
			return e
		}
		loginHome := s.loginHome
		if cmd.Root().Name() == "ra-host" {
			loginHome = s.Home
		}
		accountDir, err := config.Directory(loginHome, "controller")
		if err != nil {
			return err
		}
		account, err := cloud.LoadAccount(accountDir)
		if err != nil {
			return fmt.Errorf("请先运行 RemoteAgent login / Sign in first")
		}
		prompt := cloud.Prompt{
			Account: account,
			Show:    func(code string) { fmt.Fprintf(os.Stderr, "配对码 / Pairing code: %s (3 min)\n", code) },
			Confirm: func(_ context.Context, check string) bool {
				fmt.Fprintf(os.Stderr, "核对两端校验串 / Verify both screens: %s\n允许该主控以当前账户完全控制设备？ / Grant full shell access? [y/N] ", check)
				var reply string
				_, e := fmt.Fscanln(os.Stdin, &reply)
				return e == nil && strings.EqualFold(reply, "y")
			},
		}
		return s.serveHost(cmd.Context(), dir, cfg, &relayOptions{desktop: &prompt, fresh: fresh}, nil)
	}}
	cmd.Flags().BoolVar(&fresh, "new", false, "重新生成配对码，替换默认自动连接的主控")
	return cmd
}
