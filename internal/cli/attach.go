package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	p "remoteagent/internal/protocol"
)

func (c *clientCLI) attach() *cobra.Command {
	var resume bool
	cmd := &cobra.Command{Use: "attach <name> <id>", Short: "进入交互终端，按 Ctrl+] 离开并保留会话", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		fd := int(os.Stdin.Fd())
		if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) || c.JSON || c.JSONL {
			return errors.New("attach 需要本机交互终端，自动化请使用 input 与 read/logs")
		}
		dev, id := args[0], args[1]
		ctx, cancel := context.WithCancel(cmd.Context())
		defer cancel()
		state := c.remote(ctx, dev, p.Request{Op: "status", ID: id})
		if state.Error != nil {
			return c.Print(state)
		}
		if state.Status == nil || !state.PTY || state.Done() {
			return errors.New("需要正在运行的 PTY")
		}
		next := state.LastInput + 1
		old, err := term.MakeRaw(fd)
		if err != nil {
			return err
		}
		defer term.Restore(fd, old)
		fmt.Fprint(os.Stderr, "已连接。Ctrl+] 离开，Ctrl+C 发送到目标机。\r\n")
		output := make(chan error, 1)
		go func() {
			var off int64
			if resume {
				off = -1
			}
			output <- c.stream(ctx, dev, id, off, true, false, "")
		}()
		input := make(chan []byte)
		go func() {
			defer close(input)
			for {
				b := make([]byte, 4096)
				n, err := os.Stdin.Read(b)
				if n > 0 {
					select {
					case input <- b[:n]:
					case <-ctx.Done():
						return
					}
				}
				if err != nil || n == 0 {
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
		for {
			if q.Op != "" {
				q.ID = id
				q.Seq = next
				res := c.remote(ctx, dev, q)
				if res.Error != nil {
					return c.Print(res)
				}
				next++
			}
			select {
			case err := <-output:
				return err
			case <-ctx.Done():
				return ctx.Err()
			case data, ok := <-input:
				if !ok {
					return io.EOF
				}
				if bytes.IndexByte(data, 0x1d) >= 0 {
					return nil
				}
				q = p.Request{Op: "input", Input: data}
			case <-tick.C:
				q = size()
			}
		}
	}}
	cmd.Flags().BoolVar(&resume, "resume", false, "跳过已读历史")
	return cmd
}
