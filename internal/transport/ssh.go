package transport

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"remoteagent/internal/config"
)

// Use the local operator's OpenSSH identity and known_hosts. The only remote
// services are RemoteAgent's own loopback endpoints. No shell or reverse port.
func sshService(ctx context.Context, address string, relay bool) (net.Conn, error) {
	alias, ok := config.SSHAlias(address)
	if !ok {
		return nil, errors.New("SSH 主机别名无效")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	service := "127.0.0.1:8942"
	if relay {
		service = "127.0.0.1:9845"
	}
	args := []string{"-T", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes", "-oUpdateHostKeys=no", "-oForwardAgent=no", "-oClearAllForwardings=yes", "-oConnectTimeout=8"}
	if path := os.Getenv("RA_SSH_CONFIG"); path != "" {
		if !filepath.IsAbs(path) {
			return nil, errors.New("RA_SSH_CONFIG 需要绝对路径")
		}
		args = append(args, "-F", path)
	}
	args = append(args, "-W", service, alias)
	life, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(life, "ssh", args...)
	for _, item := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(item), "RA_") {
			cmd.Env = append(cmd.Env, item)
		}
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		in.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		cancel()
		in.Close()
		out.Close()
		return nil, err
	}
	app, wire := net.Pipe()
	go func() {
		defer in.Close()
		_, _ = io.Copy(in, wire)
	}()
	go func() {
		_, _ = io.Copy(wire, out)
		wire.Close()
		cancel()
		_ = cmd.Wait()
	}()
	return &managed{Conn: app, cleanup: cancel}, nil
}

// Only the SSH transport may send HTTP to the relay's loopback endpoint.
// The outer client never resolves the virtual name or follows redirects.
func sshRelay(address string) *http.Transport {
	return &http.Transport{
		DialContext:        func(ctx context.Context, _, _ string) (net.Conn, error) { return sshService(ctx, address, true) },
		DisableCompression: true, MaxIdleConnsPerHost: 6, MaxConnsPerHost: 32,
		IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 8192,
	}
}
