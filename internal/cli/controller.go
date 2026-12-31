package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	p "remoteagent/internal/protocol"
)

func Controller(ctx context.Context) int {
	c := &clientCLI{}
	root := &cobra.Command{Use: "ractl", Short: "RemoteAgent · 管理已配对的 Windows 与 Linux 终端", Example: `  ractl device pair build-box --address 127.0.0.1:8942
  ractl task run build-box -- whoami
  ractl session open build-box --json
  ractl tools system build-box --json`}
	c.Flags(root)
	root.PersistentFlags().BoolVar(&c.JSONL, "jsonl", false, "以逐行 JSON 输出事件")
	root.MarkFlagsMutuallyExclusive("json", "jsonl")
	root.AddCommand(c.managerCommand(), c.devices(), c.routes(), c.work(false), c.work(true), c.tools(), c.requests())
	root.AddCommand(&cobra.Command{Use: "config", Short: "读取并校验主控端配置", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := c.prepare(); err != nil {
			return err
		}
		cfg, e := config.LoadController(c.dir, c.file)
		if e != nil {
			return e
		}
		return c.Print(p.OK(cfg))
	}})
	return c.Execute(ctx, root)
}
func (c *clientCLI) simple(use, desc, action string, n int) *cobra.Command {
	return &cobra.Command{Use: use, Short: desc, Args: cobra.ExactArgs(n), RunE: func(cmd *cobra.Command, args []string) error {
		q := control.Command{Action: action}
		if n > 0 {
			q.Device = args[0]
		}
		if n > 1 {
			q.Value = args[1]
		}
		if action == "route-auto" {
			q.Action = "route-lock"
			q.Value = "auto"
		}
		if action == "invite" {
			q.Pin = args[0]
		}
		return c.Print(c.send(cmd.Context(), q))
	}}
}
func (c *clientCLI) devices() *cobra.Command {
	cmd := &cobra.Command{Use: "device", Short: "发现设备、核验身份和配对"}
	cmd.AddCommand(
		c.simple("id", "显示本主控机公钥指纹", "id", 0),
		c.simple("list", "显示已登记设备和发现的候选设备", "devices", 0),
		c.simple("show <name>", "查看本地登记的身份和通道", "show", 1),
		c.simple("discover", "只浏览局域网中主动公布的 RemoteAgent 服务", "discover", 0),
		c.simple("invite <host-id>", "为指定目标机产生十分钟内有效的一次性邀请", "invite", 1),
		c.simple("remove <name>", "删除本地登记，另需在目标端撤销授权", "remove", 1),
		&cobra.Command{
			Use: "info <name>", Short: "连接并核对目标机身份、系统和架构", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return c.Print(c.remote(cmd.Context(), args[0], p.Request{Op: "probe"}))
			},
		},
	)
	for _, action := range []string{"pair", "add"} {
		var r config.Route
		var fp string
		sub := &cobra.Command{Use: action + " <name>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			if e := r.Validate(); e != nil {
				return e
			}
			q := control.Command{Action: action, Device: args[0], Route: r, Pin: fp}
			if action == "pair" {
				code, e := secret("请粘贴目标机生成的完整配对码：")
				if e != nil {
					return e
				}
				q.Value = code
			}
			return c.Print(c.send(cmd.Context(), q))
		}}
		if action == "pair" {
			sub.Short = "使用从目标端取得的一次性配对码（从标准输入读取）"
		} else {
			sub.Short = "按已核验的指纹添加预授权设备"
			sub.Flags().StringVar(&fp, "fingerprint", "", "目标机完整身份指纹")
			_ = sub.MarkFlagRequired("fingerprint")
		}
		routeFlags(sub, &r)
		cmd.AddCommand(sub)
	}
	return cmd
}
func routeFlags(cmd *cobra.Command, r *config.Route) {
	cmd.Flags().StringVar(&r.Kind, "via", "lan", "lan、ssh、workers 或 webapi")
	cmd.Flags().StringVar(&r.Address, "address", "", "优先直连的目标 host:port，SSH 使用已配置的 ssh://别名")
	cmd.Flags().StringVar(&r.Relay, "relay", "", "双方可访问的中转 HTTPS 入口，SSH 用 ssh://别名")
	cmd.Flags().StringVar(&r.TokenEnv, "token-env", "", "管理进程环境中的中转令牌变量名，需以 RA_ 开头")
	cmd.MarkFlagsOneRequired("address", "relay")
}
func (c *clientCLI) routes() *cobra.Command {
	cmd := &cobra.Command{Use: "route", Short: "配置和测试设备的连接通道"}
	cmd.AddCommand(
		c.simple("status <name>", "验证当前策略允许的通道并显示延迟", "route-status", 1),
		c.simple("lock <name> <kind>", "仅连接指定通道，保留该通道的直连优先和中转切换", "route-lock", 2),
		c.simple("auto <name>", "恢复自动选路", "route-auto", 1),
		c.simple("remove <name> <kind>", "删除备用通道", "route-remove", 2),
	)
	var r config.Route
	set := &cobra.Command{Use: "set <name>", Args: cobra.ExactArgs(1), Short: "增配或替换一条连接通道，不改变设备身份", RunE: func(cmd *cobra.Command, args []string) error {
		if e := r.Validate(); e != nil {
			return e
		}
		return c.Print(c.send(cmd.Context(), control.Command{Device: args[0], Action: "route-set", Route: r}))
	}}
	routeFlags(set, &r)
	cmd.AddCommand(set)
	return cmd
}
func (c *clientCLI) requests() *cobra.Command {
	cmd := &cobra.Command{Use: "request", Short: "核对请求回执，避免重复操作"}
	cmd.AddCommand(&cobra.Command{Use: "list [name]", Short: "查看本机最近请求的编号和状态", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		q := control.Command{Action: "requests"}
		if len(args) > 0 {
			q.Device = args[0]
		}
		return c.Print(c.send(cmd.Context(), q))
	}}, &cobra.Command{Use: "lookup <name> <request-id>", Short: "从目标端查询原请求回执，不重发命令", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		if !p.ValidID(args[1]) {
			return errors.New("无效的请求编号")
		}
		return c.Print(c.remote(cmd.Context(), args[0], p.Request{Op: "lookup", RequestID: args[1]}))
	}})
	return cmd
}
func (c *clientCLI) tools() *cobra.Command {
	var confirm bool
	cmd := &cobra.Command{Use: "tools <module> <name> [action] [args...]", Short: "按需调用目标设备的管理工具", Long: "使用 capabilities 查询可用操作。支持 system、hardware、disk、process、software、network、maintenance、power。改变设备状态前请先查看预览。", Example: `  ractl tools capabilities build-box --json
  ractl tools system build-box --json
  ractl tools disk build-box usage
  ractl tools process build-box list`, Args: cobra.MinimumNArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		q := p.Request{Op: "tools", Name: args[0], Confirm: confirm}
		if len(args) > 2 {
			q.Action = args[2]
			q.Args = args[3:]
		}
		res := c.remote(cmd.Context(), args[1], q)
		if res.Error != nil && res.Error.Code == p.Confirmation {
			res.Error.Hint = fmt.Sprintf("请核对 %s 的操作影响，如确认执行再添加 --confirm。", args[1])
		}
		return c.Print(res)
	}}
	cmd.Flags().BoolVar(&confirm, "confirm", false, "已核对设备和影响范围并确认变更")
	return cmd
}
