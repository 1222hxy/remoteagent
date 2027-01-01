// Package control provides single-request, local-only RPC for the CLI.
package control

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/localipc"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

type Command struct {
	Role   string         `json:"role"`
	Config string         `json:"config,omitempty"`
	Action string         `json:"action"`
	Device string         `json:"device,omitempty"`
	Pin    string         `json:"pin,omitempty"`
	Route  config.Route   `json:"route,omitempty"`
	Routes []config.Route `json:"routes,omitempty"`
	Value  string         `json:"value,omitempty"`
	Call   p.Request      `json:"call,omitempty"`
}

func Claim(dir, role string) (net.Listener, error) {
	l, err := localipc.Listen(dir)
	if err != nil {
		return nil, err
	}
	tag := filepath.Join(dir, "role")
	current, e := os.ReadFile(tag)
	if os.IsNotExist(e) {
		e = store.Replace(tag, []byte(role))
	} else if e == nil && string(current) != role {
		e = fmt.Errorf("配置目录已用于其他程序")
	}
	if e != nil {
		l.Close()
		return nil, e
	}
	return l, nil
}
func Connect(ctx context.Context, dir string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	return localipc.Dial(ctx, dir)
}
func Send(ctx context.Context, c net.Conn, q Command) (p.Response, error) {
	defer c.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	payload, err := json.Marshal(q)
	if err != nil || len(payload) > p.MaxRequest {
		return p.Response{}, errors.New("本机请求过大")
	}
	req, err := http.NewRequest("POST", "http://local/control", bytes.NewReader(payload))
	if err != nil {
		return p.Response{}, err
	}
	req.Close = true
	if err = req.Write(c); err != nil {
		return p.Response{}, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(c), req)
	if err != nil {
		return p.Response{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return p.Response{}, fmt.Errorf("本机管理进程返回 %d", resp.StatusCode)
	}
	var result p.Response
	err = json.NewDecoder(io.LimitReader(resp.Body, p.MaxResponse+1024)).Decode(&result)
	if err == nil && result.Version != p.Version {
		err = errors.New("不兼容的管理进程版本")
	}
	return result, err
}

type Handler func(context.Context, Command) p.Response

func Serve(ctx context.Context, l net.Listener, role string, handle Handler) error {
	srv := &http.Server{ReadTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }, MaxHeaderBytes: 4096}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q Command
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, p.MaxRequest))
		if err != nil || r.Method != "POST" || r.URL.Path != "/control" || store.Decode(data, &q) != nil || q.Role != role {
			http.Error(w, "invalid local request", 400)
			return
		}
		result := handle(r.Context(), q)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	return srv.Serve(l)
}
