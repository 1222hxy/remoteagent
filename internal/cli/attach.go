package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	p "remoteagent/internal/protocol"
)

func (c *clientCLI) attach(persistent bool) *cobra.Command {
	var resume bool
	cmd := &cobra.Command{Use: "attach <name> <id>", Short: "进入交互终端，按 Ctrl+] 离开并保留会话", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		fd := int(os.Stdin.Fd())
		if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) || c.JSON || c.JSONL {
			return errors.New("attach 需要本机交互终端，自动化请使用 input 与 read/logs")
		}
		dev, id := args[0], args[1]
		ctx := cmd.Context()
		var off int64
		if resume {
			off = -1
		}
		finished := false
		defer func() {
			if !finished {
				fmt.Fprintln(os.Stderr, resumeHint(dev, id, off, persistent))
			}
		}()
		state := c.retryRead(ctx, dev, p.Request{Op: "status", ID: id}, func() {
			fmt.Fprintln(os.Stderr, "连接中断，正在重试会话状态查询。")
		})
		if ctx.Err() != nil {
			return exitStatus(130)
		}
		if state.Error != nil {
			return c.Print(state)
		}
		if state.Status == nil || state.ID() != id || !state.PTY || state.Done() {
			return errors.New("需要正在运行的 PTY")
		}
		next := state.LastInput + 1
		old, err := term.MakeRaw(fd)
		if err != nil {
			return err
		}
		defer term.Restore(fd, old)
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		fmt.Fprint(os.Stderr, "已连接。Ctrl+] 离开，Ctrl+C 发送到目标机。\r\n")
		output := make(chan p.Response, 1)
		var paused atomic.Bool
		read := func() {
			q := p.Request{Op: "read", ID: id, Offset: off, WaitMS: 1000}
			go func() {
				output <- c.retryRead(ctx, dev, q, func() {
					if !paused.Swap(true) {
						fmt.Fprint(os.Stderr, "\r\n[连接中断，正在续读。暂停输入，期间按键不会发送。Ctrl+] 离开]\r\n")
					}
				})
			}()
		}
		input := make(chan []byte)
		go func() {
			defer close(input)
			for {
				b := make([]byte, 4096)
				n, err := os.Stdin.Read(b)
				detach := bytes.IndexByte(b[:n], 0x1d) >= 0
				if n > 0 && (!paused.Load() || detach) {
					select {
					case input <- b[:n]:
					case <-ctx.Done():
						return
					}
				}
				if err != nil || n == 0 || detach {
					return
				}
			}
		}()
		tick := time.NewTicker(750 * time.Millisecond)
		defer tick.Stop()
		cols, rows := 0, 0
		size := func() p.Request {
			x, y, err := term.GetSize(int(os.Stdout.Fd()))
			if err != nil || x == cols && y == rows {
				return p.Request{}
			}
			cols, rows = x, y
			return p.Request{Op: "resize", Cols: x, Rows: y}
		}
		q := size()
		read()
		for {
			if q.Op != "" && !paused.Load() && ctx.Err() == nil {
				if next == 0 {
					return errors.New("输入序号已耗尽")
				}
				q.ID = id
				q.Seq = next
				// Writes get one attempt. An unknown receipt must be resolved by
				// request ID, never by sending the keystroke or resize again.
				writeCtx, stop := context.WithTimeout(ctx, 12*time.Second)
				res := c.remote(writeCtx, dev, q)
				stop()
				if res.Error != nil {
					return c.Print(res)
				}
				if res.Status == nil || res.ID() != id || res.LastInput != q.Seq {
					return c.Print(p.Uncertain(res.RequestID))
				}
				next++
			}
			q = p.Request{}
			select {
			case res := <-output:
				if ctx.Err() != nil {
					return exitStatus(130)
				}
				if res.Error != nil {
					return c.Print(res)
				}
				if !validRead(res.Status, id, off) || !res.PTY {
					return errors.New("无法核对交互终端或读取位置")
				}
				if err := rawChunks(res.Status); err != nil {
					return err
				}
				off = res.NextOffset
				if off == res.EndOffset && res.Done() {
					finished = true
					return nil
				}
				if paused.Load() && off == res.EndOffset {
					if res.LastInput != next-1 {
						return c.Print(p.Fail(p.Conflict, "输入序号已变化，请核对会话后重新接入"))
					}
					fmt.Fprint(os.Stderr, "\r\n[输出已追平，恢复输入]\r\n")
					paused.Store(false)
				}
				read()
			case <-ctx.Done():
				return exitStatus(130)
			case data, ok := <-input:
				if !ok {
					return io.EOF
				}
				if bytes.IndexByte(data, 0x1d) >= 0 {
					return nil
				}
				q = p.Request{Op: "input", Input: data}
			case <-tick.C:
				if !paused.Load() {
					q = size()
				}
			}
		}
	}}
	cmd.Flags().BoolVar(&resume, "resume", false, "跳过已读历史")
	return cmd
}
