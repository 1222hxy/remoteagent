package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"remoteagent/internal/cloud"
	"remoteagent/internal/config"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
)

type relayOptions struct {
	desktop    *cloud.Prompt
	lan        func() string
	fresh      bool
	token      func(string) string
	report     func(string, error)
	controller string
	direct     bool
	choices    []config.Route
	routes     []config.Route
}

func (s *relayOptions) flags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&s.controller, "controller", "", "指定主控指纹，只有一个已配对主控时可省略")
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

func (s *relayOptions) prepare(cmd *cobra.Command) error {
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
	s.direct = cmd.Flags().Changed("listen")
	if len(s.routes) == 0 {
		if s.controller != "" {
			return errors.New("请指定要主动连接的中转入口")
		}
		return nil
	}
	if s.controller != "" && !identity.ValidID(s.controller) {
		return errors.New("--controller 需要 ractl device id 返回的完整主控指纹")
	}
	return nil
}

// A relay has to use the same device pair on both ends. Never guess
// between multiple approved identities or grant access from a flag.
func (s *relayOptions) selectController(g *identity.Grants) (string, error) {
	if s.controller != "" {
		return s.controller, nil
	}
	peers := g.List()
	switch len(peers) {
	case 0:
		return "", errors.New("首次配对请用 --controller 指定主控指纹，或先执行 ra-host allow <主控指纹>")
	case 1:
		return peers[0], nil
	default:
		return "", errors.New("已配对多个主控，请用 --controller 选择一个。可用 ra-host peers 查看指纹")
	}
}
