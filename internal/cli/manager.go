package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/controller"
	p "remoteagent/internal/protocol"
)

type clientCLI struct {
	Settings
	dir, file string
}

func (c *clientCLI) prepare() error {
	if c.dir != "" {
		return nil
	}
	dir, e := config.Directory(c.Home, "controller")
	if e != nil {
		return e
	}
	if c.Config != "" {
		c.file, e = filepath.Abs(c.Config)
		if e != nil {
			return e
		}
	}
	c.dir = dir
	return nil
}
func (c *clientCLI) connect(ctx context.Context) (net.Conn, error) {
	if err := c.prepare(); err != nil {
		return nil, err
	}
	if conn, e := control.Connect(ctx, c.dir); e == nil {
		return conn, nil
	}
	if _, e := config.LoadController(c.dir, c.file); e != nil {
		return nil, e
	}
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	args := []string{"manager", "run", "--home", c.dir}
	if c.file != "" {
		args = append(args, "--config", c.file)
	}
	child := exec.Command(exe, args...)
	background(child)
	if e = child.Start(); e != nil {
		return nil, e
	}
	go child.Wait()
	until := time.NewTimer(5 * time.Second)
	defer until.Stop()
	for {
		if conn, err := control.Connect(ctx, c.dir); err == nil {
			return conn, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-until.C:
			return nil, errors.New("连接管理进程未就绪，请检查配置并用 manager run 前台诊断")
		case <-time.After(40 * time.Millisecond):
		}
	}
}

func (c *clientCLI) send(ctx context.Context, q control.Command) p.Response {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	q.Role = "controller"
	if q.Action == "remote" && q.Call.Mutating() && q.Call.RequestID == "" {
		q.Call.RequestID = p.NewID()
	}
	conn, e := c.connect(ctx)
	if e != nil {
		return p.Fail(p.Unreachable, "连接本地管理进程失败：%v", e)
	}
	q.Config = c.file
	v, e := control.Send(ctx, conn, q)
	if e != nil {
		if q.Action == "remote" && q.Call.Mutating() {
			return p.Uncertain(q.Call.RequestID)
		}
		return p.Fail(p.Unreachable, "本地通讯失败：%v", e)
	}
	return v
}
func (c *clientCLI) remote(ctx context.Context, device string, q p.Request) p.Response {
	return c.send(ctx, control.Command{Action: "remote", Device: device, Call: q})
}

func (c *clientCLI) managerCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "manager", Short: "本地连接管理进程（默认按需启动）"}
	cmd.AddCommand(&cobra.Command{Use: "run", Short: "前台运行本地连接管理进程", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := c.prepare(); err != nil {
			return err
		}
		cfg, err := config.LoadController(c.dir, c.file)
		if err != nil {
			return err
		}
		l, e := control.Claim(c.dir, "controller")
		if e != nil {
			return fmt.Errorf("连接管理进程已运行或目录不可用：%w", e)
		}
		return controller.Run(cmd.Context(), l, c.dir, c.file, cfg)
	}})
	for _, action := range []string{"status", "stop", "start", "resident", "on-demand"} {
		desc := map[string]string{"status": "查看状态，不会唤起进程", "stop": "停止连接管理，保留远程任务", "start": "使用配置的模式启动", "resident": "切换为常驻，直到停止或退出登录", "on-demand": "切换为空闲时退出"}[action]
		cmd.AddCommand(&cobra.Command{Use: action, Short: desc, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if err := c.prepare(); err != nil {
				return err
			}
			q := control.Command{Role: "controller", Action: action}
			if action == "stop" || action == "status" {
				conn, e := control.Connect(cmd.Context(), c.dir)
				if e != nil {
					return c.Print(p.OK(map[string]bool{"running": false}))
				}
				ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
				defer cancel()
				v, e := control.Send(ctx, conn, q)
				if e != nil {
					return e
				}
				if action == "stop" && v.Error == nil {
					// A subsequent CLI call may need a new configuration or new
					// relay credentials. Do not connect it to the retiring manager.
					for {
						select {
						case <-ctx.Done():
							return errors.New("已请求停止，但本地管理进程仍在运行")
						case <-time.After(40 * time.Millisecond):
						}
						check, e := control.Connect(ctx, c.dir)
						if e != nil {
							return c.Print(p.OK(map[string]bool{"running": false}))
						}
						check.Close()
					}
				}
				return c.Print(v)
			}
			if action == "start" {
				q.Action = "status"
			} else {
				q.Action = "resident"
				if action == "resident" {
					q.Value = "true"
				}
			}
			return c.Print(c.send(cmd.Context(), q))
		}})
	}
	return cmd
}
