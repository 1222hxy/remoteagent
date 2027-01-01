package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"remoteagent/internal/store"
	"remoteagent/internal/version"
)

type UpdateFunc func(context.Context, bool, func(int64, int64)) (map[string]any, error)

type updateState struct {
	auto, forced, checking, installing, installed, available bool
	done, total                                              int64
	latest, notes, english                                   string
	err                                                      error
}

// Higher priority requests replace pending work, never the other way round.
type updateRequest int

const (
	noRequest updateRequest = iota
	checkOnly
	automatic
	manualInstall
)

type updateCenter struct {
	mu       sync.Mutex
	s        updateState
	path     string
	request  chan struct{}
	pending  updateRequest
	stopAuto context.CancelFunc
	cancel   context.CancelFunc
	stopped  chan struct{}
}

func startUpdates(parent context.Context, dir string, run UpdateFunc) *updateCenter {
	ctx, cancel := context.WithCancel(parent)
	u := &updateCenter{path: filepath.Join(dir, "auto-update.json"), request: make(chan struct{}, 1), cancel: cancel, stopped: make(chan struct{})}
	var opt struct {
		Auto bool `json:"auto"`
	}
	u.s.auto = store.Load(u.path, &opt) == nil && opt.Auto
	if v := os.Getenv("RA_AUTO_UPDATE"); v == "0" || v == "1" {
		u.s.auto, u.s.forced = v == "1", true
	}
	u.s.checking = true
	go func() {
		defer close(u.stopped)
		tick := time.NewTicker(6 * time.Hour)
		defer tick.Stop()
		kind := automatic
		for ctx.Err() == nil {
			u.mu.Lock()
			if kind == noRequest {
				kind, u.pending = u.pending, noRequest
			}
			install := kind == manualInstall || (kind == automatic && u.s.auto)
			runCtx, stop := context.WithCancel(ctx)
			if kind == automatic && install {
				u.stopAuto = stop
			}
			u.s.checking, u.s.installing, u.s.err = true, install, nil
			u.s.done, u.s.total = 0, 0
			u.mu.Unlock()
			result, err := run(runCtx, install, func(done, total int64) {
				u.mu.Lock()
				u.s.done, u.s.total = done, total
				u.mu.Unlock()
			})
			u.mu.Lock()
			if u.stopAuto != nil && runCtx.Err() != nil && errors.Is(err, context.Canceled) {
				err = nil
			}
			stop()
			u.stopAuto = nil
			u.s.checking, u.s.installing, u.s.err = false, false, err
			if result != nil {
				u.s.latest, _ = result["latest"].(string)
				u.s.notes, _ = result["changelog"].(string)
				u.s.english, _ = result["changelog_en"].(string)
				u.s.available = result["available"] == true
				u.s.installed = result["installed"] == true
			}
			installed := u.s.installed
			u.mu.Unlock()
			if installed {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				kind = automatic
			case <-u.request:
				kind = noRequest
			}
		}
	}()
	return u
}

func (u *updateCenter) close() { u.cancel(); <-u.stopped }

func (u *updateCenter) state() updateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.s
}

func (u *updateCenter) check(kind updateRequest) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.s.installed || (u.s.checking && (kind == checkOnly || u.s.installing && u.stopAuto == nil)) {
		return
	}
	u.pending = max(u.pending, kind)
	select {
	case u.request <- struct{}{}:
	default:
	}
}

func (u *updateCenter) toggle() error {
	s := u.state()
	if s.forced {
		return nil
	}
	if err := store.Save(u.path, map[string]bool{"auto": !s.auto}); err != nil {
		return err
	}
	u.mu.Lock()
	u.s.auto = !s.auto
	if !u.s.auto && u.stopAuto != nil {
		u.stopAuto()
	}
	u.mu.Unlock()
	if !s.auto {
		u.check(automatic)
	}
	return nil
}

func (s updateState) summary(lang Language) string {
	t := lang.Text
	switch {
	case s.installed:
		return s.latest + t(" 已安装，重新打开程序生效", " installed. Reopen RemoteAgent to use it.")
	case s.checking && s.total > 0:
		pct := min(100, s.done*100/s.total)
		if pct == 100 {
			return t("校验并安装更新…", "Verifying and installing...")
		}
		bar := strings.Repeat("=", int(pct/5)) + strings.Repeat("-", 20-int(pct/5))
		return fmt.Sprintf("%s [%s] %d%%  %s / %s", t("下载中", "Downloading"), bar, pct, byteCount(s.done), byteCount(s.total))
	case s.checking:
		return t("正在检查更新…", "Checking for updates...")
	case s.err != nil:
		return t("更新未完成，按 4 查看详情", "Update unavailable. Press 4 for details.")
	case s.available:
		return t("发现新版本 ", "Update available: ") + s.latest + t("  ·  按 4 查看日志并更新", "  |  Press 4 for changes and download")
	default:
		return t("已是最新版本 ", "Up to date  ") + "v" + version.Current
	}
}

var markdownLink = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)

func (s updateState) details(lang Language) string {
	t := lang.Text
	status := s.summary(lang)
	if s.err != nil {
		status = t("检查或下载失败，按 3 重试。", "Check or download failed. Press 3 to retry.")
		if lang != English || ascii(s.err.Error()) {
			status += " " + oneLine(s.err.Error())
		}
	}
	lines := []string{status, "ra.cocoseek.xyz  |  " + t("当前版本 ", "Current ") + "v" + version.Current}
	if s.latest != "" {
		body := s.notes
		if lang == English && (s.english != "" || !ascii(body)) {
			body = s.english
		}
		body = strings.TrimSpace(plain(body))
		if body == "" {
			body = t("此版本没有提供更新说明。", "No release notes available.")
		}
		body = markdownLink.ReplaceAllString(strings.ReplaceAll(body, "**", ""), "$1")
		body = strings.ReplaceAll(body, "`", "")
		lines = append(lines, "", t("更新日志  ", "Changelog  ")+s.latest, strings.ReplaceAll(body, "## ", ""))
	}
	return strings.Join(lines, "\n")
}

func (u *updateCenter) menu(ctx context.Context, simple bool, lang Language) error {
	t := lang.Text
	notice := ""
	for {
		s := u.state()
		mode := t("关闭", "OFF")
		if s.auto {
			mode = t("开启", "ON")
		}
		if s.forced {
			mode += " (RA_AUTO_UPDATE)"
		}
		p := picker{title: t("更新中心", "Updates"), labels: []string{
			t("下载并安装新版", "Download and install latest"),
			t("自动安装更新    ", "Automatic installation    ") + mode,
			t("重新检查", "Check again"), t("返回", "Back"),
		}, pages: true, refresh: func() string { return notice + u.state().details(lang) }}
		idx, err := p.run(ctx, simple)
		if err != nil {
			return err
		}
		notice = ""
		switch idx {
		case 0:
			u.check(manualInstall)
		case 1:
			if s.forced {
				notice = t("由环境变量 RA_AUTO_UPDATE 控制。", "Controlled by RA_AUTO_UPDATE.") + "\n"
			} else if u.toggle() != nil {
				notice = t("无法保存设置。", "Could not save setting.") + "\n"
			}
		case 2:
			u.check(checkOnly)
		default:
			return nil
		}
	}
}
