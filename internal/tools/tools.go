// Package tools implements on-demand operations under the host account.
// Authorization is the responsibility of the caller.
package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Request struct {
	Name    string   `json:"name"`
	Action  string   `json:"action,omitempty"`
	Args    []string `json:"args,omitempty"`
	Confirm bool     `json:"confirm,omitempty"`
}

var (
	ErrConfirmationRequired = errors.New("confirmation_required")
	ErrUnsupported          = errors.New("unsupported")
	label                   = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
)

func (r Request) requireConfirmation(effect string) error {
	if r.Confirm {
		return nil
	}
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: 目标机 %q，%s。请核对影响后再加 --confirm", ErrConfirmationRequired, host, effect)
}

func Run(ctx context.Context, r Request) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a, n := r.Action, len(r.Args)
	switch r.Name {
	case "capabilities":
		if a == "" && n == 0 {
			return capabilities(), nil
		}
	case "system":
		if a == "" && n == 0 {
			return system(ctx)
		}
	case "hardware":
		if a == "" && n == 0 {
			return hardware(ctx)
		}
	case "disk":
		return disks(ctx, r)
	case "process":
		if (a == "" || a == "list") && n == 0 {
			return processes(ctx)
		}
		if a == "kill" && n == 2 {
			pid, e1 := strconv.ParseInt(r.Args[0], 10, 32)
			start, e2 := strconv.ParseInt(r.Args[1], 10, 64)
			if e1 != nil || e2 != nil || pid <= 4 || start <= 0 || int(pid) == os.Getpid() || int(pid) == os.Getppid() {
				return nil, errors.New("进程受保护或参数无效，请使用进程列表中的 PID 和 started_ms")
			}
			if err := r.requireConfirmation(fmt.Sprintf("将强制结束 PID %d（started_ms=%d），未保存的数据可能丢失", pid, start)); err != nil {
				return nil, err
			}
			if err := killProcess(ctx, int(pid), start); err != nil {
				return nil, err
			}
			return map[string]any{"termination_requested": pid}, nil
		}
	case "software":
		if (a == "" || a == "list") && n == 0 {
			return software(ctx, "list", "")
		}
		if (a == "install" || a == "uninstall" || a == "update") && n == 1 {
			id := r.Args[0]
			if !packageID.MatchString(id) {
				return nil, errors.New("软件包 ID 无效")
			}
			verb := map[string]string{"install": "安装", "uninstall": "卸载", "update": "更新"}[a]
			if err := r.requireConfirmation(fmt.Sprintf("将%s软件包 %s，包管理器可能同时变更其他依赖包", verb, id)); err != nil {
				return nil, err
			}
			return software(ctx, a, id)
		}
	case "network":
		if (a == "" || a == "interfaces") && n == 0 {
			return net.Interfaces()
		}
		if (a == "dns" || a == "ping") && n == 1 {
			return network(ctx, a, r.Args[0])
		}
	case "maintenance":
		if a == "" {
			a = "services"
		}
		if (a == "services" || a == "startup" || a == "logs") && n == 0 {
			return maintenance(ctx, a)
		}
	case "power":
		if (a == "shutdown" || a == "reboot" || a == "hibernate") && n == 0 {
			verb := map[string]string{"shutdown": "关机", "reboot": "重启", "hibernate": "休眠"}[a]
			if err := r.requireConfirmation("将立即" + verb + "，影响整台设备的所有用户和会话"); err != nil {
				return nil, err
			}
			return power(ctx, a)
		}
	default:
		return nil, fmt.Errorf("%w: tool %q", ErrUnsupported, r.Name)
	}
	return nil, fmt.Errorf("invalid action or argument count for %s", r.Name)
}

func network(ctx context.Context, action, host string) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return nil, errors.New("address zones are not supported")
		}
	} else {
		if len(host) > 253 {
			return nil, errors.New("hostname too long")
		}
		for _, s := range strings.Split(strings.TrimSuffix(host, "."), ".") {
			if !label.MatchString(s) {
				return nil, errors.New("expected one hostname or IP address")
			}
		}
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if action == "dns" {
		return addrs, nil
	}
	if len(addrs) == 0 {
		return nil, errors.New("no addresses")
	}
	ip := addrs[0].Unmap()
	if ip.IsMulticast() || ip.IsUnspecified() || ip.String() == "255.255.255.255" {
		return nil, errors.New("expected unicast address")
	}
	return ping(ctx, ip.String())
}

// Limit both in-memory capture and the response sent to the controller.
type output struct {
	buf       bytes.Buffer
	truncated bool
}

func (w *output) Write(p []byte) (int, error) {
	keep := min(len(p), (256<<10)-w.buf.Len())
	w.buf.Write(p[:keep])
	w.truncated = w.truncated || keep < len(p)
	return len(p), nil
}

// Callers supply an absolute platform path and an argument vector, never a
// user-provided executable. Scripts, if any, are fixed strings.
func command(ctx context.Context, exe string, args ...string) (string, error) {
	if !filepath.IsAbs(exe) {
		return "", fmt.Errorf("%w: invalid executable path", ErrUnsupported)
	}
	c := exec.CommandContext(ctx, exe, args...)
	var stdout, stderr output
	c.Stdout = &stdout
	c.Stderr = &stderr
	c.WaitDelay = 2 * time.Second
	err := c.Run()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s is unavailable", ErrUnsupported, exe)
		}
		msg := strings.TrimSpace(stderr.buf.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.buf.String())
		}
		return "", fmt.Errorf("%s: %w: %.1024s", filepath.Base(exe), err, msg)
	}
	if stdout.truncated {
		return stdout.buf.String() + "\n[truncated]", nil
	}
	return strings.TrimSpace(stdout.buf.String()), nil
}
