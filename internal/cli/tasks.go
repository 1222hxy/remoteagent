package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	p "remoteagent/internal/protocol"
)

func (c *clientCLI) work(persistent bool) *cobra.Command {
	name, desc := "task", "一次性命令，独立执行并保留结果"
	if persistent {
		name, desc = "session", "持久终端，跨调用保留目录和环境"
	}
	group := &cobra.Command{Use: name, Short: desc}
	group.AddCommand(&cobra.Command{Use: "list <name>", Short: "列出当前主控机拥有的任务和会话", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return c.Print(c.remote(cmd.Context(), args[0], p.Request{Op: "list"}))
	}})
	if persistent {
		group.AddCommand(c.start("open"), c.operation("close", "kill", "结束此持久终端"), c.operation("detach", "detach", "声明会话已空闲，按配置超时回收"))
	} else {
		group.AddCommand(c.start("start"), c.start("run"), c.operation("kill", "kill", "终止任务"))
	}
	group.AddCommand(
		c.operation("status", "status", "查看进程状态与输出位置"),
		c.operation("interrupt", "interrupt", "请求中断前台程序"),
		c.operation("resize", "resize", "调整交互终端尺寸"),
		c.operation("eof", "eof", "关闭普通管道的输入"),
		c.operation("input", "input", "追加输入，不默认发送回车"),
		c.logs(persistent), c.attach(persistent),
	)
	return group
}

func (c *clientCLI) start(action string) *cobra.Command {
	var q p.Request
	var timeout time.Duration
	desc := map[string]string{"open": "创建持久终端，默认使用目标系统 Shell", "run": "等待一次性任务结束并输出结果", "start": "提交任务并立即返回编号"}[action]
	args, usage := cobra.MinimumNArgs(2), action+" <name> -- <program> [args...]"
	if action == "open" {
		args = cobra.MinimumNArgs(1)
		usage = "open <name> [-- <shell> [args...]]"
	}
	cmd := &cobra.Command{Use: usage, Short: desc, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 1 && cmd.ArgsLenAtDash() != 1 {
			return errors.New("请在程序名之前加 -- 分隔 CLI 选项与远端参数")
		}
		if timeout < 0 {
			return errors.New("--timeout 不可为负")
		}
		if q.RequestID != "" && !p.ValidID(q.RequestID) {
			return errors.New("--request-id 应为 32 位十六进制字符串")
		}
		q.Op = "start"
		if action == "open" {
			q.Op = "open"
		}
		q.TimeoutMS = timeout.Milliseconds()
		// Make EOF part of the initial request, even if the receipt is lost.
		q.CloseStdin = action == "run" && !q.PTY
		q.Args = args[1:]
		dev := args[0]
		res := c.remote(cmd.Context(), dev, q)
		if res.Error != nil {
			return c.Print(res)
		}
		if res.Status == nil || !p.ValidID(res.ID()) {
			return c.Print(p.Uncertain(res.RequestID))
		}
		if action != "run" || res.State == "start_failed" {
			if e := c.Print(res); e != nil {
				return e
			}
			if res.State == "start_failed" {
				return exitStatus(1)
			}
			return nil
		}
		if c.JSONL {
			if e := c.Print(res); e != nil {
				return e
			}
		} else if q.PTY && !c.JSON {
			fmt.Fprintf(os.Stderr, "交互任务 %s，另开终端用 ractl task attach %s %s 接入。\n", res.ID(), dev, res.ID())
		}
		return c.stream(cmd.Context(), dev, res.ID(), 0, true, false, &res)
	}}
	cmd.Flags().StringVar(&q.Dir, "dir", "", "目标机工作目录")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "运行超时时间，如 10m，0 为不限制")
	cmd.Flags().StringVar(&q.RequestID, "request-id", "", "可选客户端请求编号，仅用于同一操作")
	if action != "open" {
		cmd.Flags().BoolVar(&q.PTY, "pty", false, "分配伪终端，合并输出流")
	}
	cmd.Flags().IntVar(&q.Cols, "cols", 0, "终端列数")
	cmd.Flags().IntVar(&q.Rows, "rows", 0, "终端行数")
	return cmd
}
func (c *clientCLI) operation(action, op, desc string) *cobra.Command {
	var q p.Request
	var stdin, line bool
	usage := action + " <name> <id>"
	args := cobra.ExactArgs(2)
	if op == "input" {
		usage += " [text]"
		args = cobra.RangeArgs(2, 3)
	}
	cmd := &cobra.Command{Use: usage, Short: desc, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
		q.ID = args[1]
		q.Op = op
		if op == "input" {
			if stdin == (len(args) == 3) {
				return errors.New("请提供文本或用 --stdin 传入内容")
			}
			if stdin {
				b, e := io.ReadAll(io.LimitReader(os.Stdin, p.MaxInput+1))
				if e != nil {
					return e
				}
				q.Input = b
			} else {
				q.Input = []byte(args[2])
			}
			if line {
				status := c.remote(cmd.Context(), args[0], p.Request{Op: "status", ID: q.ID})
				if status.Error != nil {
					return c.Print(status)
				}
				if status.Status == nil || status.ID() != q.ID {
					return c.Print(p.Fail(p.Failure, "未能核对输入目标，未发送输入"))
				}
				if q.Seq == 0 {
					q.Seq = status.LastInput + 1
					if q.Seq == 0 {
						return c.Print(p.Fail(p.Conflict, "输入序号已耗尽"))
					}
				}
				if status.PTY {
					q.Input = append(q.Input, '\r')
				} else {
					q.Input = append(q.Input, '\n')
				}
			}
			if len(q.Input) == 0 || len(q.Input) > p.MaxInput {
				return fmt.Errorf("输入应为 1 到 %d 字节", p.MaxInput)
			}
		}
		return c.Print(c.remote(cmd.Context(), args[0], q))
	}}
	if op == "input" {
		cmd.Flags().BoolVar(&stdin, "stdin", false, "从标准输入读取最多 32 KiB")
		cmd.Flags().BoolVar(&line, "line", false, "追加回车或换行")
	}
	if op == "resize" {
		cmd.Flags().IntVar(&q.Cols, "cols", 80, "列数")
		cmd.Flags().IntVar(&q.Rows, "rows", 24, "行数")
	}
	if op != "status" && op != "detach" && op != "kill" {
		cmd.Flags().Uint64Var(&q.Seq, "seq", 0, "输入序号，默认依据最新状态计算")
	}
	return cmd
}
func (c *clientCLI) logs(persistent bool) *cobra.Command {
	name := "logs"
	if persistent {
		name = "read"
	}
	var offset int64
	var follow, resume bool
	cmd := &cobra.Command{Use: name + " <name> <id>", Short: "从字节位置读取缓存输出", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		if offset < 0 {
			return errors.New("offset 不能为负数")
		}
		if resume {
			offset = -1
		}
		if follow && c.JSON {
			return errors.New("持续跟随请使用 --jsonl 或默认文本格式")
		}
		return c.stream(cmd.Context(), args[0], args[1], offset, follow, persistent, nil)
	}}
	cmd.Flags().Int64Var(&offset, "offset", 0, "起始字节位置")
	cmd.Flags().BoolVar(&resume, "resume", false, "从上次读取的位置继续")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "持续读取至任务结束，Ctrl+C 只停止查看")
	cmd.MarkFlagsMutuallyExclusive("offset", "resume")
	return cmd
}
func rawChunks(s *p.Status) error {
	if s.Gap {
		fmt.Fprintf(os.Stderr, "[缓存已覆盖，最早可读位置 %d]\n", s.FirstOffset)
	}
	for _, part := range s.Chunks {
		w := os.Stdout
		if part.Stream == "stderr" {
			w = os.Stderr
		}
		if _, e := w.Write(part.Data); e != nil {
			return e
		}
	}
	return nil
}

// Retry only a read of the same ID and byte position. The manager is
// responsible for route selection and authenticating every new connection.
func (c *clientCLI) retryRead(ctx context.Context, dev string, q p.Request, onRetry func()) p.Response {
	if q.Op != "read" && q.Op != "status" {
		return p.Fail(p.Invalid, "仅允许重试只读请求")
	}
	budget, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	delay := 250 * time.Millisecond
	res := p.Fail(p.Unreachable, "已停止读取")
	for budget.Err() == nil {
		attempt, stop := context.WithTimeout(budget, 10*time.Second)
		res = c.remote(attempt, dev, q)
		stop()
		if res.Error == nil || res.Error.Code != p.Unreachable || budget.Err() != nil {
			return res
		}
		if onRetry != nil {
			onRetry()
			onRetry = nil
		}
		select {
		case <-budget.Done():
		case <-time.After(delay):
			delay = min(2*time.Second, delay*2)
		}
	}
	return res
}

// Advance only across the bytes in the reply or an explicit cache gap.
func validRead(s *p.Status, id string, offset int64) bool {
	if s == nil || s.ID() != id || s.State == "" || s.NextOffset < s.FirstOffset || s.NextOffset > s.EndOffset {
		return false
	}
	start := s.NextOffset
	for _, chunk := range s.Chunks {
		start -= int64(len(chunk.Data))
	}
	if start < s.FirstOffset || (start == s.NextOffset && start < s.EndOffset) {
		return false
	}
	if s.Gap {
		return start == s.FirstOffset && offset < start
	}
	return offset < 0 || offset == start
}

func resumeHint(dev, id string, offset int64, persistent bool) string {
	action := "task logs"
	if persistent {
		action = "session read"
	}
	return fmt.Sprintf("续读请用 ractl %s %q %q --offset %d --follow", action, dev, id, max(offset, 0))
}

// A single JSON response stays bounded even when a command is very verbose.
// For a full continuous stream use --jsonl.
func (c *clientCLI) stream(ctx context.Context, dev, id string, offset int64, follow, persistent bool, started *p.Response) error {
	var collected []p.Chunk
	var total int
	var gap bool
	var first, end int64
	for {
		q := p.Request{Op: "read", ID: id, Offset: offset}
		var result p.Response
		if follow {
			q.WaitMS = 1000
			result = c.retryRead(ctx, dev, q, func() {
				fmt.Fprintf(os.Stderr, "[连接中断，正在尝试续读 %q，最多等待 30 秒]\n", id)
			})
		} else {
			result = c.remote(ctx, dev, q)
		}
		interrupted := ctx.Err() != nil
		if interrupted {
			result = p.Fail(p.Failure, "已停止本地读取，未发送远端终止请求")
		} else if result.Error == nil && !validRead(result.Status, id, offset) {
			result = p.Fail(p.Failure, "无法核对目标任务或读取位置")
		}
		if started != nil {
			result.RequestID = started.RequestID
		}
		if result.Error != nil {
			result.Device = dev
			result.Error.Hint = resumeHint(dev, id, offset, persistent) + "。" + result.Error.Hint
			if c.JSON || c.JSONL {
				result.Status = &p.Status{NextOffset: max(offset, 0), FirstOffset: first, EndOffset: end, Chunks: collected, Gap: gap}
				if persistent {
					result.SessionID = id
				} else {
					result.TaskID = id
				}
			}
			err := c.Print(result)
			if interrupted {
				return exitStatus(130)
			}
			return err
		}
		first, end = result.FirstOffset, result.EndOffset
		offset = result.NextOffset
		complete := offset >= result.EndOffset && (!follow || result.Done())
		switch {
		case c.JSON:
			gap = gap || result.Gap
			for _, chunk := range result.Chunks {
				collected = append(collected, chunk)
				total += len(chunk.Data)
				for total > 4<<20 || len(collected) > 4096 {
					total -= len(collected[0].Data)
					collected[0] = p.Chunk{}
					collected = collected[1:]
					gap = true
				}
			}
			if complete {
				result.Chunks = collected
				result.Gap = gap
				if e := c.Print(result); e != nil {
					return e
				}
			}
		case c.JSONL:
			if len(result.Chunks) > 0 || complete || result.Gap {
				if e := c.Print(result); e != nil {
					return e
				}
			}
		default:
			if err := rawChunks(result.Status); err != nil {
				return fmt.Errorf("%w。%s", err, resumeHint(dev, id, q.Offset, persistent))
			}
		}
		if complete {
			if !c.JSON && !c.JSONL && result.Reason != "" {
				fmt.Fprintln(os.Stderr, result.Reason)
			}
			if started != nil && (result.ExitCode == nil || *result.ExitCode != 0) {
				if !c.JSON && !c.JSONL {
					fmt.Fprint(os.Stderr, "远程任务 "+id+" "+result.State)
					if result.ExitCode != nil {
						fmt.Fprintf(os.Stderr, " (exit=%d)", *result.ExitCode)
					}
					fmt.Fprintln(os.Stderr)
				}
				return exitStatus(1)
			}
			return nil
		}
	}
}
