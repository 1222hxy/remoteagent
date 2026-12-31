package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"remoteagent/internal/config"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
)

// Sharing is a visible session owned by the operator at the target. It is
// deliberately never activated by a persisted route or the controller.
type sharing struct {
	controller string
	duration   time.Duration
	direct     bool
	choices    []config.Route
	routes     []config.Route
	stop       <-chan struct{}
}

func (s *sharing) flags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&s.controller, "controller", "", "本次协助唯一允许的主控完整指纹")
	f.DurationVar(&s.duration, "duration", time.Hour, "本次协助的有效时间，最长 8h")
	s.choices = []config.Route{
		{Kind: "webapi", TokenEnv: "RA_HOST_TOKEN"},
		{Kind: "workers", TokenEnv: "RA_WORKERS_HOST_TOKEN"},
		{Kind: "ssh", TokenEnv: "RA_SSH_HOST_TOKEN"},
		{Kind: "lan", TokenEnv: "RA_LAN_HOST_TOKEN"},
	}
	for i, flag := range []string{"webapi", "workers", "ssh", "lan-relay"} {
		r := &s.choices[i]
		what := "HTTPS 入口"
		if r.Kind == "ssh" {
			what = "ssh://别名"
		}
		f.StringVar(&r.Relay, flag, "", fmt.Sprintf("主动连接 %s 中转的 %s，令牌取自 %s", r.Kind, what, r.TokenEnv))
	}
}

func (s *sharing) prepare(cmd *cobra.Command) error {
	for _, r := range s.choices {
		if r.Relay == "" {
			continue
		}
		if err := r.Validate(); err != nil {
			return fmt.Errorf("%s: %w", r.Kind, err)
		}
		if !p.ValidRelayToken(os.Getenv(r.TokenEnv)) {
			return fmt.Errorf("请先设置 %s 的目标端令牌 %s，需要 32 到 4096 字节的有效 Bearer 令牌", r.Kind, r.TokenEnv)
		}
		s.routes = append(s.routes, r)
	}
	if len(s.routes) == 0 {
		if s.controller != "" || cmd.Flags().Changed("duration") {
			return errors.New("请指定要主动连接的中转入口")
		}
		return nil
	}
	if !identity.ValidID(s.controller) {
		return errors.New("中转协助需用 --controller 指定 ractl device id 返回的完整主控指纹")
	}
	if s.duration <= 0 || s.duration > 8*time.Hour {
		return errors.New("--duration 必须大于 0 且不超过 8h")
	}
	s.direct = cmd.Flags().Changed("listen")
	if !s.direct && cmd.Flags().Changed("advertise") {
		return errors.New("公告直连地址时请显式指定 --listen")
	}
	return nil
}

func (s *sharing) consent(ctx context.Context, localID string) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stderr.Fd())) {
		return errors.New("请在目标机的交互终端内前台开启协助，并核对本次主控指纹")
	}
	fmt.Fprintf(os.Stderr, "\n目标机 %s\n主控机 %s\n", localID, s.controller)
	for _, r := range s.routes {
		fmt.Fprintf(os.Stderr, "中转 %s  %s\n", r.Kind, r.Relay)
	}
	fmt.Fprintf(os.Stderr, "配对后的该主控可在 %s 内使用本账户的完整 Shell 权限。\n", s.duration)
	fmt.Fprint(os.Stderr, "请独立核对主控身份。若同意，输入主控指纹最后 8 位，再按回车。其它输入取消。\n> ")
	reader := bufio.NewReader(os.Stdin)
	confirmed := make(chan bool, 1)
	stopped := make(chan struct{})
	s.stop = stopped
	go func() {
		defer close(stopped)
		response, err := reader.ReadString('\n')
		ok := err == nil && strings.TrimSpace(response) == s.controller[len(s.controller)-8:]
		confirmed <- ok
		if ok {
			_, _ = reader.ReadString('\n') // Enter or EOF ends the foreground share.
		}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case ok := <-confirmed:
		if !ok {
			return errors.New("已取消本次协助")
		}
	}
	fmt.Fprintln(os.Stderr, "本次协助已确认。按回车或 Ctrl+C 随时结束。")
	return nil
}
