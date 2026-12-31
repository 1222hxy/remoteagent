package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
)

func disks(ctx context.Context, r Request) (any, error) {
	if r.Action == "clean" && len(r.Args) == 0 {
		dir, err := os.UserCacheDir()
		if err != nil {
			return nil, err
		}
		return cleanCache(ctx, dir, r)
	}
	path := systemDrive()
	if len(r.Args) > 0 {
		path = r.Args[0]
		if !filepath.IsAbs(path) || strings.HasPrefix(filepath.ToSlash(path), "//") {
			return nil, errors.New("expected an absolute local path")
		}
	}
	if (r.Action == "" || r.Action == "usage") && len(r.Args) <= 1 {
		return disk.UsageWithContext(ctx, path)
	}
	if r.Action != "large" || len(r.Args) < 1 || len(r.Args) > 2 {
		return nil, errors.New("expected usage [path], large <directory> [minimum_MiB] or clean")
	}
	mib := int64(100)
	if len(r.Args) == 2 {
		v, err := strconv.ParseInt(r.Args[1], 10, 32)
		if err != nil || v <= 0 {
			return nil, errors.New("expected a positive minimum in MiB")
		}
		mib = v
	}
	return largest(ctx, path, mib<<20)
}

type fileSize struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

type scan struct {
	Files   []fileSize `json:"files"`
	Skipped int        `json:"skipped"`
	Partial bool       `json:"partial"`
}

func largest(ctx context.Context, path string, minimum int64) (scan, error) {
	var result scan
	visited := 0
	err := filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if name == path {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				return errors.New("expected a directory, not a symlink or file")
			}
		}
		visited++
		if visited > 100000 {
			result.Partial = true
			return fs.SkipAll
		}
		if err != nil {
			result.Skipped++
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			result.Skipped++
			return nil
		}
		if !info.Mode().IsRegular() || info.Size() < minimum {
			return nil
		}
		result.Files = append(result.Files, fileSize{name, info.Size()})
		slices.SortStableFunc(result.Files, func(a, b fileSize) int { return cmp.Compare(b.Bytes, a.Bytes) })
		if len(result.Files) > 20 {
			result.Files = result.Files[:20]
		}
		return nil
	})
	return result, err
}

// Never accept a path from the caller for cleanup. Only stale files directly
// inside this application's private cache are eligible. Never recurse.
func cleanCache(ctx context.Context, cache string, r Request) (any, error) {
	path := filepath.Join(cache, "remoteagent", "tmp")
	effect := fmt.Sprintf("将删除 %q 顶层超过 24 小时的 ra-*.tmp 普通文件，不处理子目录", path)
	if err := r.requireConfirmation(effect); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(cache)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]int{"deleted": 0}, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, name := range []string{"remoteagent", filepath.Join("remoteagent", "tmp")} {
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]int{"deleted": 0}, nil
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("refusing non-directory or linked cache")
		}
	}
	tmp, err := root.OpenRoot(filepath.Join("remoteagent", "tmp"))
	if err != nil {
		return nil, err
	}
	defer tmp.Close()
	files, err := fs.ReadDir(tmp.FS(), ".")
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	count := 0
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := file.Name()
		if !strings.HasPrefix(name, "ra-") || !strings.HasSuffix(name, ".tmp") {
			continue
		}
		info, err := tmp.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := tmp.Remove(name); err != nil {
			return nil, fmt.Errorf("removed %d files before error: %w", count, err)
		}
		count++
	}
	return map[string]int{"deleted": count}, nil
}
