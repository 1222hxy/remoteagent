package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/version"
)

const updateOrigin = "https://ra.cocoseek.xyz/dl/updates/"
const updateLimit = 96 << 20

type release struct {
	Tag        string `json:"tag_name"`
	Body       string `json:"body"`
	BodyEN     string `json:"body_en"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name   string `json:"name"`
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	} `json:"assets"`
}

func (s *Settings) updateCommand() *cobra.Command {
	var check bool
	cmd := &cobra.Command{Use: "update", Short: "通过 ra.cocoseek.xyz 校验并更新当前程序，下次启动生效", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		result, err := updateClient(cmd.Context(), !check, nil)
		if err != nil {
			return p.Fail(p.Failure, "更新失败：%v", err).Error
		}
		return s.Print(p.OK(result))
	}}
	cmd.Flags().BoolVar(&check, "check", false, "只检查版本，不修改文件")
	return cmd
}

// Only the local operator can opt into startup updates. No MCP request
// controls the URL, binary selection, or update channel.
func autoUpdate(ctx context.Context) {
	if os.Getenv("RA_AUTO_UPDATE") != "1" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := updateClient(ctx, true, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "自动更新未完成：", err)
	} else if result["installed"] == true {
		fmt.Fprintln(os.Stderr, "新版已安装，下次启动生效：", result["latest"])
	}
}

func stable(tag string) ([3]int, error) {
	var v [3]int
	parts := strings.Split(strings.TrimPrefix(tag, "v"), ".")
	if len(parts) != 3 {
		return v, errors.New("版本号无效")
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 31)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return v, errors.New("版本号无效")
		}
		v[i] = int(n)
	}
	return v, nil
}

func updateClient(ctx context.Context, install bool, progress func(int64, int64)) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	fetch := func(ctx context.Context, path string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, updateOrigin+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "RemoteAgent/"+version.Current)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("ra.cocoseek.xyz HTTP %d", resp.StatusCode)
		}
		var buf bytes.Buffer
		var dst io.Writer = &buf
		if path != "latest" && progress != nil {
			progress(0, limit)
			dst = io.MultiWriter(&buf, &downloadProgress{total: limit, report: progress})
		}
		n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
		if n > limit {
			return nil, errors.New("下载超过大小限制")
		}
		return buf.Bytes(), err
	}
	checkCtx, stop := context.WithTimeout(ctx, 12*time.Second)
	data, err := fetch(checkCtx, "latest", 2<<20)
	stop()
	if err != nil {
		return nil, err
	}
	var rel release
	if json.Unmarshal(data, &rel) != nil || rel.Draft || rel.Prerelease {
		return nil, errors.New("没有可用的稳定版本")
	}
	v, err := stable(rel.Tag)
	if err != nil {
		return nil, err
	}
	current, err := stable(version.Current)
	if err != nil {
		return nil, err
	}
	newer := false
	for i, n := range v {
		if n != current[i] {
			newer = n > current[i]
			break
		}
	}
	result := map[string]any{"current": version.Current, "latest": rel.Tag, "available": newer, "installed": false, "changelog": rel.Body, "changelog_en": rel.BodyEN}
	if !newer || !install {
		return result, nil
	}
	self, ok := debug.ReadBuildInfo()
	if !ok || runtime.GOARCH != "amd64" {
		return nil, errors.New("当前构建没有匹配的发布包")
	}
	prefix := "remoteagent-cli-"
	name := filepath.Base(self.Path)
	switch name {
	case "remoteagent":
		prefix = "remoteagent-"
		if runtime.GOOS == "windows" {
			name = "RemoteAgent"
		}
	case "ra-host", "ractl":
	default:
		return nil, errors.New("当前程序不支持自动更新")
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	asset := prefix + strings.TrimPrefix(rel.Tag, "v") + "-" + runtime.GOOS + "-amd64.zip"
	for _, a := range rel.Assets {
		if a.Name != asset {
			continue
		}
		hash, hasPrefix := strings.CutPrefix(a.Digest, "sha256:")
		decoded, decodeErr := hex.DecodeString(hash)
		if a.Size <= 0 || a.Size > updateLimit || !hasPrefix || decodeErr != nil || len(decoded) != sha256.Size {
			return nil, errors.New("发布包大小或摘要无效")
		}
		archive, err := fetch(ctx, asset, a.Size)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(archive)
		if int64(len(archive)) != a.Size || "sha256:"+hex.EncodeToString(sum[:]) != a.Digest {
			return nil, errors.New("发布包 SHA-256 校验失败")
		}
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		if err := installArchive(ctx, archive, exe, name, self.Path); err != nil {
			return nil, err
		}
		result["installed"] = true
		return result, nil
	}
	return nil, fmt.Errorf("未找到 %s", asset)
}

type downloadProgress struct {
	done, total int64
	report      func(int64, int64)
}

func (d *downloadProgress) Write(b []byte) (int, error) {
	d.done += int64(len(b))
	d.report(d.done, d.total)
	return len(b), nil
}

func installArchive(ctx context.Context, archive []byte, exe, name, program string) error {
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return err
	}
	old, err := os.Lstat(exe)
	if err != nil {
		return err
	}
	if !old.Mode().IsRegular() {
		return errors.New("更新目标不是普通文件")
	}
	for _, entry := range z.File {
		if entry.Name != name || !entry.Mode().IsRegular() || entry.UncompressedSize64 > updateLimit {
			continue
		}
		r, err := entry.Open()
		if err != nil {
			return err
		}
		defer r.Close()
		temp, err := os.MkdirTemp(filepath.Dir(exe), ".ra-update-*")
		if err != nil {
			return err
		}
		defer os.Remove(temp)
		next := filepath.Join(temp, name)
		defer os.Remove(next)
		f, err := os.OpenFile(next, os.O_CREATE|os.O_EXCL|os.O_WRONLY, old.Mode().Perm())
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(r, updateLimit+1))
		if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
			return err
		}
		if uint64(n) != entry.UncompressedSize64 {
			return errors.New("程序大小不符")
		}
		info, err := buildinfo.ReadFile(next)
		if err != nil || info.Path != program {
			return errors.New("程序身份不匹配")
		}
		target := map[string]string{}
		for _, s := range info.Settings {
			target[s.Key] = s.Value
		}
		if target["GOOS"] != runtime.GOOS || target["GOARCH"] != runtime.GOARCH {
			return errors.New("目标平台不匹配")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if runtime.GOOS != "windows" {
			return os.Rename(next, exe)
		}
		previous := filepath.Join(temp, "previous.exe")
		if err := os.Rename(exe, previous); err != nil {
			return err
		}
		if err := os.Rename(next, exe); err != nil {
			return errors.Join(err, os.Rename(previous, exe))
		}
		_ = os.Remove(previous)
		return nil
	}
	return errors.New("发布包缺少目标程序")
}
