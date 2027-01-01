// Package cli renders machine-readable results separately from local diagnostics.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/version"
)

type Settings struct {
	Home, Config string
	loginHome    string
	JSON, JSONL  bool
}

func (s *Settings) Flags(root *cobra.Command) {
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.CompletionOptions.DisableDefaultCmd = true
	root.Version = version.Current
	flags := root.PersistentFlags()
	flags.StringVar(&s.Home, "home", "", "独立私有数据目录，默认使用当前用户配置目录")
	flags.StringVar(&s.Config, "config", "", "指定 JSON 配置文件")
	flags.BoolVar(&s.JSON, "json", false, "以单个 JSON 对象输出")
}
func (s *Settings) Execute(ctx context.Context, root *cobra.Command) int {
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	var done exitStatus
	if errors.As(err, &done) {
		return int(done)
	}
	var fault *p.Fault
	if !errors.As(err, &fault) {
		fault = &p.Fault{Code: p.Invalid, Message: err.Error()}
	}
	if s.JSON || s.JSONL {
		_ = json.NewEncoder(os.Stdout).Encode(p.Response{Version: p.Version, Error: fault})
	} else {
		fmt.Fprintln(os.Stderr, fault)
	}
	return fault.Exit()
}

type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", e) }
func (s *Settings) Print(r p.Response) error {
	if s.JSON || s.JSONL {
		if r.Status != nil && len(r.Chunks) != 0 {
			status := *r.Status
			status.Chunks = displayChunks(status.Chunks)
			r.Status = &status
		}
		if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
			return err
		}
	} else {
		if len(r.Data) > 0 {
			var v string
			if json.Unmarshal(r.Data, &v) == nil {
				fmt.Println(v)
			} else {
				pretty, _ := json.MarshalIndent(r.Data, "", "  ")
				fmt.Println(string(pretty))
			}
		}
		if r.Status != nil {
			fmt.Printf("%s  %s", r.ID(), r.State)
			if r.ExitCode != nil {
				fmt.Printf("  exit=%d", *r.ExitCode)
			}
			if r.Reason != "" {
				fmt.Printf("  %s", r.Reason)
			}
			fmt.Println()
		}
		if r.Error != nil {
			fmt.Fprintln(os.Stderr, r.Error)
			if r.RequestID != "" {
				fmt.Fprintln(os.Stderr, "request_id:", r.RequestID)
			}
			if r.Error.Hint != "" {
				fmt.Fprintln(os.Stderr, r.Error.Hint)
			}
		}
	}
	if r.Error != nil {
		return exitStatus(r.Error.Exit())
	}
	return nil
}

// Adjacent reads can split a UTF-8 character. Coalesce only within one stream
// and one JSON event, keeping the original bytes for binary and legacy encodings.
func displayChunks(in []p.Chunk) []p.Chunk {
	out := make([]p.Chunk, 0, len(in))
	for _, chunk := range in {
		n := len(out)
		if n > 0 && out[n-1].Stream == chunk.Stream {
			out[n-1].Data = append(out[n-1].Data, chunk.Data...)
		} else {
			chunk.Data = chunk.Data[:len(chunk.Data):len(chunk.Data)]
			out = append(out, chunk)
		}
	}
	for i := range out {
		if utf8.Valid(out[i].Data) {
			out[i].Text = string(out[i].Data)
		}
	}
	return out
}
func secret(prompt string) (string, error) {
	var b []byte
	var err error
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, prompt)
		b, err = term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
	} else {
		b, err = io.ReadAll(io.LimitReader(os.Stdin, 4097))
	}
	if err != nil || len(b) == 0 || len(b) > 4096 {
		return "", errors.New("从标准输入读取凭据失败")
	}
	return strings.TrimSpace(string(b)), nil
}
