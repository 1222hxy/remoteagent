// Package config implements strict, versioned user settings. Credentials live
// in private state or the environment, not in either configuration file.
package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"remoteagent/internal/identity"
	"remoteagent/internal/localipc"
	"remoteagent/internal/session"
	"remoteagent/internal/store"
)

type Host struct {
	Version   int    `json:"version"`
	Listen    string `json:"listen"`
	Advertise bool   `json:"advertise"`
	Sessions  struct {
		Buffer int    `json:"output_buffer_bytes"`
		Idle   string `json:"detached_idle_timeout"`
		Retain string `json:"finished_retention"`
		Max    int    `json:"max_jobs"`
	} `json:"sessions"`
}

type Controller struct {
	Version int `json:"version"`
	Manager struct {
		Mode string `json:"mode"`
		Idle string `json:"idle_timeout"`
	} `json:"manager"`
	Discovery struct {
		Enabled bool `json:"enabled"`
	} `json:"discovery"`
	Routing struct {
		Mode     string   `json:"mode"`
		Priority []string `json:"priority"`
		Timeout  string   `json:"probe_timeout"`
	} `json:"routing"`
}

var Kinds = []string{"lan", "ssh", "workers", "webapi"}

func DefaultController() Controller {
	c := Controller{Version: 1}
	c.Manager.Mode = "on_demand"
	c.Manager.Idle = "10m"
	c.Discovery.Enabled = true
	c.Routing.Mode = "auto"
	c.Routing.Priority = slices.Clone(Kinds)
	c.Routing.Timeout = "3s"
	return c
}
func DefaultHost() Host {
	h := Host{Version: 1, Listen: "127.0.0.1:8942"}
	l := session.Defaults()
	h.Sessions.Buffer = l.Buffer
	h.Sessions.Max = l.MaxJobs
	h.Sessions.Idle = l.Idle.String()
	h.Sessions.Retain = l.Retain.String()
	return h
}
func Directory(explicit, role string) (string, error) {
	dir := explicit
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "remoteagent", role)
	}
	dir, e := filepath.Abs(dir)
	if e != nil {
		return "", e
	}
	if err := localipc.SecureDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}
func load(dir, custom, name string, c any) error {
	path := custom
	if path == "" {
		path = filepath.Join(dir, name)
	}
	err := store.Load(path, c)
	if custom == "" && os.IsNotExist(err) {
		return nil
	}
	return err
}
func LoadController(dir, custom string) (Controller, error) {
	c := DefaultController()
	if err := load(dir, custom, "controller.json", &c); err != nil {
		return c, err
	}
	if c.Version != 1 || !slices.Contains([]string{"on_demand", "resident"}, c.Manager.Mode) {
		return c, fmt.Errorf("controller 配置版本或 manager.mode 无效")
	}
	if d, e := duration(c.Manager.Idle, 24*time.Hour); e != nil || d < time.Second {
		return c, fmt.Errorf("manager.idle_timeout 应在 1s 到 24h 之间")
	}
	if d, e := duration(c.Routing.Timeout, time.Minute); e != nil || d < 100*time.Millisecond {
		return c, fmt.Errorf("routing.probe_timeout 应在 100ms 到 1m 之间")
	}
	if c.Routing.Mode != "auto" && !slices.Contains(Kinds, c.Routing.Mode) {
		return c, fmt.Errorf("routing.mode 无效")
	}
	if len(c.Routing.Priority) == 0 {
		return c, fmt.Errorf("routing.priority 不能为空")
	}
	for i, k := range c.Routing.Priority {
		if !slices.Contains(Kinds, k) || slices.Contains(c.Routing.Priority[:i], k) {
			return c, fmt.Errorf("无效或重复的通道 %q", k)
		}
	}
	return c, nil
}
func LoadHost(dir, custom string) (Host, error) {
	h := DefaultHost()
	// Accept legacy configurations without retaining or advertising old commands.
	input := struct {
		*Host
		LegacyTasks json.RawMessage `json:"mcp_tasks"`
	}{Host: &h}
	if err := load(dir, custom, "host.json", &input); err != nil {
		return h, err
	}
	_, err := h.Limits()
	return h, err
}
func duration(s string, maximum time.Duration) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 || d > maximum {
		return 0, fmt.Errorf("无效时长 %q，最大允许 %s", s, maximum)
	}
	return d, nil
}
func (h Host) Limits() (session.Limits, error) {
	l := session.Limits{Buffer: h.Sessions.Buffer, MaxJobs: h.Sessions.Max}
	if h.Version != 1 || l.Buffer < 1024 || l.Buffer > 64<<20 || l.MaxJobs < 1 || l.MaxJobs > 1024 {
		return l, fmt.Errorf("host 版本、缓存大小或任务数无效")
	}
	host, port, err := net.SplitHostPort(h.Listen)
	if _, portErr := strconv.ParseUint(port, 10, 16); err != nil || portErr != nil || strings.ContainsAny(host, "/?#@ \t\r\n") {
		return l, fmt.Errorf("listen 需为 host:port，端口应为 0 到 65535 的数字")
	}
	if l.Idle, err = duration(h.Sessions.Idle, 7*24*time.Hour); err != nil {
		return l, err
	}
	if l.Retain, err = duration(h.Sessions.Retain, 7*24*time.Hour); err != nil {
		return l, err
	}
	return l, nil
}

// A route may include a direct peer, a shared rendezvous, or both.
type Route struct {
	AutoLAN  bool   `json:"auto_lan,omitempty"`
	Kind     string `json:"kind"`
	Address  string `json:"address,omitempty"`
	Relay    string `json:"relay,omitempty"`
	TokenEnv string `json:"token_env,omitempty"`
}
type Device struct {
	Name   string  `json:"name"`
	Pin    string  `json:"fingerprint"`
	Routes []Route `json:"routes"`
	Mode   string  `json:"mode,omitempty"`
}

var nameRE = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$")
var envRE = regexp.MustCompile("^RA_[A-Z0-9_]+$")

func ValidName(s string) bool { return nameRE.MatchString(s) }

func (r Route) Legs() []Route {
	var paths []Route
	if r.AutoLAN {
		return []Route{r}
	}
	if r.Address != "" {
		paths = append(paths, Route{Kind: r.Kind, Address: r.Address})
	}
	if r.Relay != "" {
		paths = append(paths, Route{Kind: r.Kind, Relay: r.Relay, TokenEnv: r.TokenEnv})
	}
	return paths
}

// SSH uses a local, explicitly configured OpenSSH host alias. No credentials,
// command strings or remote service ports are accepted in the alias.
func SSHAlias(address string) (string, bool) {
	alias, ok := strings.CutPrefix(address, "ssh://")
	return alias, ok && nameRE.MatchString(alias)
}

func PrivateAddress(address string) bool {
	ip, port, err := net.SplitHostPort(address)
	return err == nil && port == "8942" && net.ParseIP(ip).To4() != nil && net.ParseIP(ip).IsPrivate()
}

func (r Route) Validate() error {
	if r.AutoLAN {
		if r.Kind != "lan" || r.Relay != "" || r.TokenEnv != "" || (r.Address != "" && !PrivateAddress(r.Address)) {
			return fmt.Errorf("自动直连仅支持局域网地址和端口 8942")
		}
		return nil
	}
	if !slices.Contains(Kinds, r.Kind) {
		return fmt.Errorf("不支持的通道 %q", r.Kind)
	}
	if r.Address == "" && r.Relay == "" {
		return fmt.Errorf("请指定直连地址 --address 或双方共用的 --relay")
	}
	if r.Address != "" {
		host, port, err := net.SplitHostPort(r.Address)
		n, e := strconv.ParseUint(port, 10, 16)
		if r.Kind == "ssh" {
			_, alias := SSHAlias(r.Address)
			if !alias {
				return fmt.Errorf("SSH 直连地址应为 ssh://别名")
			}
		} else if err != nil || e != nil || n == 0 || host == "" || strings.ContainsAny(host, "/?#@ \t\r\n") {
			return fmt.Errorf("直连地址应为 host:port，中转入口请使用 --relay")
		}
	}
	if r.Relay == "" {
		if r.TokenEnv != "" {
			return fmt.Errorf("--token-env 只能和 --relay 一起使用")
		}
		return nil
	}
	if !envRE.MatchString(r.TokenEnv) {
		return fmt.Errorf("请指定 RA_ 开头的中转令牌环境变量名")
	}
	if r.Kind == "ssh" {
		if _, ok := SSHAlias(r.Relay); !ok {
			return fmt.Errorf("SSH 中转地址应为 ssh://别名")
		}
		return nil
	}
	if r.Kind == "webapi" && strings.HasSuffix(r.Relay, "/remoteagent") {
		base := strings.TrimSuffix(r.Relay, "/remoteagent")
		if strings.HasSuffix(base, "/") {
			return fmt.Errorf("中转路径无效")
		}
		return ValidateRelayURL(base, false)
	}
	return ValidateRelayURL(r.Relay, r.Kind != "workers")
}

func ValidateRelayURL(raw string, allowLoopback bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") ||
		strings.ContainsAny(raw, "?#") || (u.EscapedPath() != "" && u.EscapedPath() != "/") ||
		(u.Scheme != "https" && !(u.Scheme == "http" && allowLoopback && net.ParseIP(u.Hostname()).IsLoopback())) {
		return fmt.Errorf("中转入口使用 HTTPS 地址，HTTP 仅限 IP 回环测试")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return fmt.Errorf("中转端口应为 1 到 65535 的数字")
		}
	}
	return nil
}

func (d Device) Validate() error {
	if !nameRE.MatchString(d.Name) || !identity.ValidID(d.Pin) || len(d.Routes) == 0 {
		return fmt.Errorf("无效的设备别名、身份指纹或空通道")
	}
	seen := map[string]bool{"auto": true, "": true}
	for _, r := range d.Routes {
		if err := r.Validate(); err != nil {
			return err
		}
		if seen[r.Kind] {
			return fmt.Errorf("通道重复")
		}
		seen[r.Kind] = true
	}
	if !seen[d.Mode] {
		return fmt.Errorf("此设备没有指定通道 %q", d.Mode)
	}
	return nil
}
