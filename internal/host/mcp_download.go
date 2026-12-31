package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	p "remoteagent/internal/protocol"
)

func (h *Engine) download(ctx context.Context, id string, a mcpArgs) p.Response {
	var source, dest, expected string
	timeout := 3600
	if !a.take("url", &source) || !a.take("path", &dest) || !validPath(dest) || !a.take("sha256", &expected) || !a.take("timeout_seconds", &timeout) || timeout < 1 || timeout > 86400 || len(a) != 0 {
		return p.Fail(p.Invalid, "下载需要 HTTPS 地址和目标文件路径")
	}
	u, err := url.Parse(source)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return p.Fail(p.Invalid, "需要不含用户凭据的 HTTPS 地址")
	}
	if b, e := hex.DecodeString(expected); expected != "" && (e != nil || len(b) != sha256.Size) {
		return p.Fail(p.Invalid, "无效的 SHA-256")
	}
	params, _ := json.Marshal([]any{source, dest, expected, timeout})
	return h.submit(ctx, id, "download_file", mcpArgs{"download": params}, 0, time.Duration(timeout)*time.Second, func(bg context.Context, progress func(int64, int64)) p.Response {
		client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 8 || req.URL.Scheme != "https" || req.URL.User != nil {
				return errors.New("无效的重定向")
			}
			return nil
		}}
		return fetchFile(bg, client, source, dest, expected, progress)
	})
}

func fetchFile(ctx context.Context, client *http.Client, source, dest, expected string, progress func(int64, int64)) p.Response {
	if _, err := os.Lstat(dest); err == nil {
		return p.Fail(p.Conflict, "目标文件已存在")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fileError(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return p.Fail(p.Invalid, "下载地址无效")
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fileError(ctx.Err())
		}
		return p.Fail(p.Unreachable, "无法连接下载服务器")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return p.Fail(p.Failure, "下载服务器返回 HTTP %d", resp.StatusCode)
	}
	f, err := os.CreateTemp(filepath.Dir(dest), ".ra-download-*")
	if err != nil {
		return fileError(err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	sum := sha256.New()
	writer := io.MultiWriter(f, sum)
	var written int64
	buf := make([]byte, 128<<10)
	for {
		n, e := resp.Body.Read(buf)
		if n > 0 {
			if _, err = writer.Write(buf[:n]); err != nil {
				return fileError(err)
			}
			written += int64(n)
			progress(written, resp.ContentLength)
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return p.Fail(p.Failure, "下载中断")
		}
	}
	if resp.ContentLength >= 0 && written != resp.ContentLength {
		return p.Fail(p.Failure, "下载文件长度不符")
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	if expected != "" && !strings.EqualFold(expected, digest) {
		return p.Fail(p.Failure, "SHA-256 校验不匹配")
	}
	if err = f.Close(); err != nil {
		return fileError(err)
	}
	if ctx.Err() != nil {
		return fileError(ctx.Err())
	}
	if err = moveNew(f.Name(), dest); err != nil {
		return fileError(err)
	}
	return p.OK(map[string]any{"path": dest, "size_bytes": written, "sha256": digest})
}
