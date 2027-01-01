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

	"remoteagent/internal/cloud"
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
	root := hostCommand(ctx, &s)
	s.Flags(root)
	root.AddCommand(s.updateCommand())
	return s.Execute(ctx, root)
}

func hostCommand(ctx context.Context, s *Settings) *cobra.Command {
	root := &cobra.Command{Use: "ra-host", Short: "在此设备运行受配对保护的 RemoteAgent 执行端", Long: "只在受信设备运行。配对即授予本账户权限，默认仅在本机监听。"}
	var listen, mcpURL, name string
	var relay relayOptions
	var advertise bool
	serve := &cobra.Command{Use: "serve", Short: "运行执行端，使用已保存的配对授权", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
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
		if e := relay.prepare(cmd); e != nil {
			return e
		}
		var mcp *cloud.Client
		if cmd.Flags().Changed("mcp") || cmd.Flags().Changed("name") {
			mcp, e = cloud.New(mcpURL, name, os.Getenv(cloud.TokenEnv))
			if e != nil {
				return e
			}
		}
		if (mcp != nil || len(relay.routes) != 0) && !relay.direct && cmd.Flags().Changed("advertise") {
			return errors.New("公告直连地址时请显式指定 --listen")
		}
		autoUpdate(ctx)
		return s.serveHost(ctx, dir, cfg, &relay, mcp)
	}}
	serve.Long = "配对授权持续到撤销，启动无需交互。MCP 独立于主控配对，启动 MCP 即授予受信 Worker 以当前账户执行命令、截图及读写文件的权限。仅直连时默认监听 127.0.0.1:8942。启用中转或 MCP 时如需同时直连，请显式指定 --listen。"
	serve.Example = "  ra-host serve --webapi https://relay.example.com\n  ra-host serve --listen 127.0.0.1:8942 --ssh ssh://relay\n  ra-host serve --mcp https://worker.example.com --name home-pc"
	serve.Flags().StringVar(&listen, "listen", "", "直连监听 IP:端口，启用中转或 MCP 时默认不监听")
	serve.Flags().StringVar(&mcpURL, "mcp", "", "主动连接 MCP Worker 的 HTTPS 根地址，令牌取自 "+cloud.TokenEnv)
	serve.Flags().StringVar(&name, "name", "", "与 --mcp 同用的唯一设备别名")
	serve.Flags().BoolVar(&advertise, "advertise", false, "在指定私网接口上公布 RemoteAgent 服务")
	relay.flags(serve)
	root.AddCommand(serve, autoHost(s))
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
	return root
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

func (s *Settings) serveHost(parent context.Context, dir string, cfg config.Host, relay *relayOptions, mcp *cloud.Client) error {
	return runHost(parent, dir, cfg, relay, mcp, func(startup map[string]any, _ *identity.Grants, _ host.ActivitySource) error {
		if err := s.Print(p.OK(startup)); err != nil {
			return err
		}
		if !s.JSON && !s.JSONL {
			fmt.Fprintln(os.Stderr, "配对授予当前账户的完整权限。按 Ctrl+C 停止执行端。")
		}
		return nil
	})
}

func runHost(parent context.Context, dir string, cfg config.Host, relay *relayOptions, mcp *cloud.Client, ready func(map[string]any, *identity.Grants, host.ActivitySource) error) error {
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
	if relay.desktop != nil {
		enroll, err := cloud.NewDesk(key.ID).Host(parent, dir, grants, localLAN(), relay.fresh, *relay.desktop)
		if err != nil {
			return err
		}
		tokens, err := enroll.Tokens(dir)
		if err != nil {
			return err
		}
		relay.controller = enroll.Peer
		relay.routes = enroll.Routes
		relay.token = func(ref string) string { return tokens[ref] }
	}
	startup := map[string]any{"fingerprint": key.ID, "state": "running"}
	var engine *host.Engine
	var controller string
	if len(relay.routes) != 0 {
		controller, e = relay.selectController(grants)
		if e != nil {
			return e
		}
		engine, e = host.NewPinned(key, grants, limits, controller)
		if e != nil {
			return e
		}
		startup["controller"] = controller
	} else {
		engine = host.New(key, grants, limits)
	}
	defer engine.Close()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var listeners []net.Listener
	if relay.desktop != nil {
		stop := watchLAN(ctx, engine, relay.report)
		relay.lan = engine.LAN
		defer stop()
		startup["auto_lan"] = true
	}
	if (controller == "" && mcp == nil) || relay.direct {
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
	if controller != "" {
		token := relay.token
		if token == nil {
			token = os.Getenv
		}
		meeting, e := transport.MeetWithTokens(ctx, key.ID, controller, relay.routes, token, func(kind string, err error) {
			if relay.report != nil {
				relay.report(kind, err)
			} else if err != nil {
				fmt.Fprintf(os.Stderr, "%s 中转连接异常，%v\n", kind, err)
			}
		})
		if e != nil {
			return e
		}
		defer meeting.Close()
		listeners = append(listeners, meeting)
		var channels []string
		for _, r := range relay.routes {
			channels = append(channels, r.Kind)
		}
		startup["relays"] = channels
	}
	// Remove credentials before any transport can start a task.
	for _, name := range []string{"RA_HOST_TOKEN", "RA_RELAY_TOKEN", "RA_LAN_HOST_TOKEN", "RA_SSH_HOST_TOKEN", "RA_WORKERS_HOST_TOKEN", cloud.TokenEnv} {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	var activity host.ActivitySource
	if mcp != nil {
		engine.EnableAudit(dir)
		if relay.report != nil {
			activity = engine.WatchMCP()
		}
		startup["mcp_name"] = mcp.Name()
		startup["mcp_control"] = mcp.Control()
		if mcp.Control() && relay.report == nil {
			fmt.Fprintln(os.Stderr, "MCP 远程控制已开启：允许以当前账户执行任意命令、截图及读写文件")
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			mcp.Run(ctx, func(call context.Context, data []byte) []byte {
				return engine.MCP(call, mcp.Control(), data)
			}, func(err error) {
				if relay.report != nil {
					relay.report("mcp", err)
				} else if err == nil {
					fmt.Fprintf(os.Stderr, "MCP 设备 %s 已连接\n", mcp.Name())
				} else {
					fmt.Fprintf(os.Stderr, "MCP 连接异常，将自动重试，%v\n", err)
				}
			})
		}()
		defer func() {
			cancel()
			<-done
		}()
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
			if result.Error == nil && controller != "" && a.Action == "revoke" && a.Value == controller {
				time.AfterFunc(150*time.Millisecond, cancel)
			}
			return result
		})
	}()
	if err := ready(startup, grants, activity); err != nil {
		return err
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
