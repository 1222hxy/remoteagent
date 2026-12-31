package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

func readMultiple(ctx context.Context, a mcpArgs) p.Response {
	var paths []string
	size := 4096
	if !a.take("paths", &paths) || len(paths) < 1 || len(paths) > 16 || !a.take("max_bytes_per_file", &size) || size < 4 || size > 16384 || len(a) != 0 {
		return p.Fail(p.Invalid, "指定 1 到 16 个路径，每个文件读取 4 到 16384 字节")
	}
	files := make([]json.RawMessage, 0, len(paths))
	budget := 112 << 10
	for _, name := range paths {
		if ctx.Err() != nil {
			return fileError(ctx.Err())
		}
		if !validPath(name) {
			return p.Fail(p.Invalid, "无效的文件路径")
		}
		r := readFile(name, "utf8", 0, size, true)
		if r.Error != nil {
			r = p.OK(map[string]any{"path": name, "error": r.Error})
		}
		if len(r.Data) > budget {
			if len(files) == 0 {
				return p.Fail(p.Invalid, "单项结果过大，请减小 max_bytes_per_file")
			}
			break
		}
		files = append(files, r.Data)
		budget -= len(r.Data)
	}
	return p.OK(map[string]any{"files": files, "next_index": len(files), "has_more": len(files) < len(paths)})
}

func directoryTree(ctx context.Context, a mcpArgs) p.Response {
	root := "."
	depth, limit, offset := 3, 200, 0
	var hidden bool
	var exclude []string
	if !a.take("path", &root) || !validPath(root) || !a.take("depth", &depth) || depth < 1 || depth > 12 ||
		!a.take("hidden", &hidden) || !a.take("limit", &limit) || limit < 1 || limit > 500 || !a.take("offset", &offset) || offset < 0 ||
		!a.take("exclude", &exclude) || len(exclude) > 32 || len(a) != 0 {
		return p.Fail(p.Invalid, "目录树参数无效，深度 1 到 12，每页 1 到 500 项")
	}
	skip := map[string]bool{}
	for _, name := range exclude {
		if name == "" || strings.ContainsAny(name, "/\\") {
			return p.Fail(p.Invalid, "exclude 仅接受文件或目录名称")
		}
		skip[name] = true
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return fileError(err)
	}
	entries := []string{}
	budget, seen, visited, skipped := 96<<10, 0, 0, 0
	more, partial := false, false
	err = filepath.WalkDir(root, func(name string, d fs.DirEntry, e error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if visited >= 100000 {
			partial = true
			return fs.SkipAll
		}
		visited++
		if e != nil {
			if name == root {
				return e
			}
			skipped++
			return nil
		}
		if name == root {
			if !d.IsDir() {
				return errors.New("起点必须是目录")
			}
			return nil
		}
		if skip[d.Name()] || (!hidden && strings.HasPrefix(d.Name(), ".")) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel, e := filepath.Rel(root, name)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		level := 1 + strings.Count(rel, "/")
		if d.IsDir() {
			rel += "/"
		}
		seen++
		if seen > offset {
			encoded, _ := json.Marshal(rel)
			if len(entries) >= limit || len(encoded)+1 > budget {
				more = true
				return fs.SkipAll
			}
			entries = append(entries, rel)
			budget -= len(encoded) + 1
		}
		if d.IsDir() && level >= depth {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return fileError(err)
	}
	return p.OK(map[string]any{"entries": entries, "has_more": more, "next_offset": offset + len(entries), "skipped": skipped, "partial": partial || skipped > 0})
}

const editLimit = 2 << 20

type replacement struct {
	Old string  `json:"old_text"`
	New *string `json:"new_text"`
}

func editSource(path string) (os.FileInfo, []byte, error) {
	info, err := regularFile(path)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(info, current) {
		return nil, nil, errors.New("文件已变化")
	}
	data, err := io.ReadAll(io.LimitReader(f, editLimit+1))
	return current, data, err
}

// editFile runs as one receipted task. Replacements apply to the preceding
// result, but no changes reach the original file until all have matched.
func (h *Engine) editFile(ctx context.Context, a mcpArgs) p.Response {
	var name, expect string
	var dry bool
	var edits []replacement
	if store.Decode(a["edits"], &edits) != nil || len(edits) < 1 || len(edits) > 16 {
		return p.Fail(p.Invalid, "需要 1 到 16 项替换")
	}
	delete(a, "edits")
	if !a.take("path", &name) || !validPath(name) || !a.take("dry_run", &dry) || !a.take("expected_sha256", &expect) || len(a) > 0 {
		return p.Fail(p.Invalid, "无效的编辑参数")
	}
	h.fileWrite.Lock()
	defer h.fileWrite.Unlock()
	if ctx.Err() != nil {
		return fileError(ctx.Err())
	}
	info, source, err := editSource(name)
	if err != nil {
		return fileError(err)
	}
	if len(source) > editLimit || !utf8.Valid(source) || bytes.IndexByte(source, 0) >= 0 {
		return p.Fail(p.Invalid, "仅支持不超过 2 MiB 的 UTF-8 文本")
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(source))
	if expect != "" && !strings.EqualFold(expect, hash) {
		return p.Fail(p.Conflict, "文件内容与预期版本不同")
	}
	current := string(source)
	changes := make([]map[string]any, 0, len(edits))
	for i, e := range edits {
		if e.Old == "" || e.New == nil || strings.ContainsRune(*e.New, 0) {
			return p.Fail(p.Invalid, "第 %d 项需要非空 old_text 和 new_text", i+1)
		}
		pos := strings.Index(current, e.Old)
		if pos < 0 || strings.Contains(current[pos+1:], e.Old) {
			return p.Fail(p.Conflict, "第 %d 项未找到唯一匹配，未写入", i+1)
		}
		if len(current)-len(e.Old)+len(*e.New) > editLimit {
			return p.Fail(p.Invalid, "替换后文件超过 2 MiB")
		}
		changes = append(changes, map[string]any{"line": 1 + strings.Count(current[:pos], "\n"), "old_text": preview([]byte(e.Old)), "new_text": preview([]byte(*e.New))})
		current = current[:pos] + *e.New + current[pos+len(e.Old):]
	}
	changed := current != string(source)
	if !dry && changed {
		if err := commitEdit(ctx, name, info, source, current); err != nil {
			if errors.Is(err, errEditChanged) {
				return p.Fail(p.Conflict, "%v", err)
			}
			return fileError(err)
		}
	}
	return p.OK(map[string]any{"dry_run": dry, "applied": !dry && changed, "changes": changes, "before_sha256": hash, "after_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(current)))})
}

var errEditChanged = errors.New("编辑期间文件已变化，未写入")

func commitEdit(ctx context.Context, name string, info os.FileInfo, source []byte, current string) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".ra-edit-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(current)
	if err == nil {
		err = f.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	latest, data, err := editSource(name)
	if err != nil {
		return err
	}
	if !os.SameFile(info, latest) || latest.Mode() != info.Mode() || !bytes.Equal(source, data) {
		return errEditChanged
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return os.Rename(f.Name(), name)
}
