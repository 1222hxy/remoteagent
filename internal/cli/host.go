package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/discovery"
	"remoteagent/internal/host"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/transport"
)

func Host(ctx context.Context) int {
	var s Settings
	root := &cobra.Command{Use: "ra-host", Short: "在此设备运行受配对保护的 RemoteAgent 执行端", Long: "只在受信设备运行。配对即授予本账户权限，默认仅在本机监听。"}
	s.Flags(root)
	var listen string
	var share sharing
	var advertise bool
	serve := &cobra.Command{Use: "serve", Short: "前台运行，按 Ctrl+C 停止并关闭任务", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		dir, e := config.Directory(s.Home, "host")
		if e != nil {
			return e
		}
		cfg, e := config.LoadHost(dir, s.Config)
		if e != nil {
			return e
		}
		if cmd.Flags().Changed("listen") {
			cfg.Listen = listen
		}
		if cmd.Flags().Changed("advertise") {
			cfg.Advertise = advertise
		}
		if e := share.prepare(cmd); e != nil {
			return e
		}
		return s.serveHost(ctx, dir, cfg, &share)
	}}
	serve.Long = "仅直连时默认监听 127.0.0.1:8942。指定中转时，目标机须前台核对主控指纹，主动连接中转。需要同时直连时请显式指定 --listen。"
	serve.Example = "  ra-host serve --controller <主控指纹> --webapi https://relay.example.com\n  ra-host serve --listen 127.0.0.1:8942 --controller <主控指纹> --ssh ssh://relay"
	serve.Flags().StringVar(&listen, "listen", "", "直连监听 IP:端口，中转时默认不监听")
	serve.Flags().BoolVar(&advertise, "advertise", false, "在指定私网接口上公布 RemoteAgent 服务")
	share.flags(serve)
	root.AddCommand(serve)
	for _, item := range []struct {
		name, desc string
		count      int
	}{
		{"id", "查看本机身份指纹", 0}, {"pair-code", "生成十分钟有效的一次性配对码，妥善保管", 0},
		{"accept", "从标准输入接收可信主控机的一次性邀请，授予本账户权限", 0},
		{"allow <controller-id>", "按已核验的主控机公钥指纹授权", 1}, {"revoke <controller-id>", "撤销授权并中断此主控机的连接", 1},
		{"peers", "查看已授权的主控机", 0}, {"stop", "停止本机执行端，终止运行中的任务", 0},
		{"config", "校验并显示执行端配置", 0},
	} {
		root.AddCommand(&cobra.Command{Use: item.name, Short: item.desc, Args: cobra.ExactArgs(item.count), RunE: func(cmd *cobra.Command, args []string) error {
			dir, e := config.Directory(s.Home, "host")
			if e != nil {
				return e
			}
			a := control.Command{Role: "host", Action: cmd.Name()}
			if a.Action == "config" {
				cfg, e := config.LoadHost(dir, s.Config)
				if e != nil {
					return e
				}
				return s.Print(p.OK(cfg))
			}
			if len(args) > 0 {
				a.Value = args[0]
			}
			if a.Action == "accept" {
				a.Value, e = secret("请粘贴可信主控机的邀请令牌：")
				if e != nil {
					return e
				}
			}
			if conn, err := control.Connect(ctx, dir); err == nil {
				result, e := control.Send(ctx, conn, a)
				if e != nil {
					return e
				}
				return s.Print(result)
			}
			if a.Action == "stop" {
				return errors.New("未找到运行中的执行端")
			}
			l, e := control.Claim(dir, "host")
			if e != nil {
				return e
			}
			defer l.Close()
			key, e := identity.LoadOrCreate(dir)
			if e != nil {
				return e
			}
			g, e := identity.Open(dir, key)
			if e != nil {
				return e
			}
			return s.Print(admin(key, g, func(v string) error { return g.Set(v, false) }, a))
		}})
	}
	return s.Execute(ctx, root)
}

func admin(key *identity.Key, g *identity.Grants, revoke func(string) error, a control.Command) p.Response {
	var err error
	var peer string
	switch a.Action {
	case "id":
		return p.OK(key.ID)
	case "peers":
		return p.OK(g.List())
	case "pair-code":
		code, e := g.Issue()
		if e == nil {
			return p.OK(code)
		}
		err = e
	case "allow":
		peer = a.Value
		err = g.Set(peer, true)
	case "revoke":
		peer = a.Value
		err = revoke(peer)
	case "accept":
		peer, err = g.Accept(a.Value)
	default:
		return p.Fail(p.Invalid, "未知的管理操作")
	}
	if err != nil {
		return p.Fail(p.Denied, "%v", err)
	}
	return p.OK(map[string]any{"controller": peer, "authorized": g.Contains(peer)})
}

func (s *Settings) serveHost(parent context.Context, dir string, cfg config.Host, share *sharing) error {
	limits, e := cfg.Limits()
	if e != nil {
		return e
	}
	local, e := control.Claim(dir, "host")
	if e != nil {
		return e
	}
	defer local.Close()
	key, e := identity.LoadOrCreate(dir)
	if e != nil {
		return e
	}
	grants, e := identity.Open(dir, key)
	if e != nil {
		return e
	}
	startup := map[string]any{"fingerprint": key.ID, "state": "running"}
	var engine *host.Engine
	var ctx context.Context
	var cancel context.CancelFunc
	shared := len(share.routes) != 0
	if shared {
		if e := share.consent(parent, key.ID); e != nil {
			return e
		}
		until := time.Now().Add(share.duration)
		engine, e = host.NewShare(key, grants, limits, share.controller, until)
		if e != nil {
			return e
		}
		ctx, cancel = context.WithDeadline(parent, until)
		startup["controller"], startup["active_until"] = share.controller, until
		go func() {
			select {
			case <-share.stop:
				cancel()
			case <-ctx.Done():
			}
		}()
		defer fmt.Fprintln(os.Stderr, "本次协助已结束。")
	} else {
		ctx, cancel = context.WithCancel(parent)
		engine = host.New(key, grants, limits)
	}
	defer engine.Close()
	defer cancel()
	var listeners []net.Listener
	if !shared || share.direct {
		direct, e := net.Listen("tcp", cfg.Listen)
		if e != nil {
			return e
		}
		defer direct.Close()
		startup["listen"] = direct.Addr().String()
		if cfg.Advertise {
			shutdown, e := discovery.Advertise(direct.Addr(), key.ID)
			if e != nil {
				return e
			}
			defer shutdown()
		}
		listeners = append(listeners, direct)
	}
	if shared {
		meeting, e := transport.Meet(ctx, key.ID, share.controller, share.routes, func(kind string, err error) {
			fmt.Fprintf(os.Stderr, "%s 中转连接异常，%v\n", kind, err)
		})
		if e != nil {
			return e
		}
		defer meeting.Close()
		listeners = append(listeners, meeting)
		var channels []string
		for _, r := range share.routes {
			channels = append(channels, r.Kind)
		}
		startup["relays"] = channels
	}
	// Credentials for the relay never belong in a remote task's environment.
	for _, name := range []string{"RA_HOST_TOKEN", "RA_RELAY_TOKEN", "RA_LAN_HOST_TOKEN", "RA_SSH_HOST_TOKEN", "RA_WORKERS_HOST_TOKEN"} {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	ended := make(chan error, len(listeners)+1)
	for _, l := range listeners {
		go func() { ended <- engine.Serve(ctx, l) }()
	}
	go engine.Collect(ctx)
	go func() {
		ended <- control.Serve(ctx, local, "host", func(_ context.Context, a control.Command) p.Response {
			if a.Action == "stop" {
				time.AfterFunc(150*time.Millisecond, cancel)
				return p.OK("正在停止执行端")
			}
			result := admin(key, grants, engine.Revoke, a)
			if result.Error == nil && shared && a.Action == "revoke" && a.Value == share.controller {
				time.AfterFunc(150*time.Millisecond, cancel)
			}
			return result
		})
	}()
	if err := s.Print(p.OK(startup)); err != nil {
		return err
	}
	if !shared && !s.JSON {
		fmt.Fprintln(os.Stderr, "配对授予当前账户的完整权限。按 Ctrl+C 结束。")
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-ended:
		if ctx.Err() != nil || errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
