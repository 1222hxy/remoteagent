package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	p "remoteagent/internal/protocol"
)

func inspectFiles(ctx context.Context, tool string, a mcpArgs) p.Response {
	var root string
	if tool == "search_files" || tool == "grep_files" {
		root = "."
	}
	if !a.take("path", &root) || !validPath(root) {
		return p.Fail(p.Invalid, "路径无效")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return fileError(err)
	}
	if tool == "get_file_info" {
		if len(a) != 0 {
			return p.Fail(p.Invalid, "无效的文件参数")
		}
		info, err := os.Lstat(root)
		if err != nil {
			return fileError(err)
		}
		kind := "special"
		switch {
		case info.Mode().IsRegular():
			kind = "file"
		case info.IsDir():
			kind = "directory"
		case info.Mode()&os.ModeSymlink != 0:
			kind = "symlink"
		}
		result := map[string]any{"path": root, "type": kind, "mode": info.Mode().String(), "modified": info.ModTime().UTC().Format(time.RFC3339Nano)}
		if kind == "file" {
			result["size_bytes"] = info.Size()
		}
		if kind == "symlink" {
			if target, e := os.Readlink(root); e == nil {
				result["target"] = target
			}
		}
		return p.OK(result)
	}
	limit := 30
	if !a.take("limit", &limit) || limit < 1 || limit > 100 {
		return p.Fail(p.Invalid, "limit 应为 1 到 100")
	}
	if tool == "read_lines" {
		start := 1
		if !a.take("start_line", &start) || start < 1 || len(a) != 0 {
			return p.Fail(p.Invalid, "起始行号从 1 开始")
		}
		return linePage(ctx, root, start, limit)
	}
	pattern := "*"
	var query string
	var offset int
	var hidden, sensitive bool
	var re *regexp.Regexp
	if tool == "grep_files" {
		if !a.take("query", &query) || query == "" || len(query) > 1024 {
			return p.Fail(p.Invalid, "需要搜索表达式")
		}
	} else if a["pattern"] == nil {
		return p.Fail(p.Invalid, "需要文件名匹配模式")
	}
	if !a.take("pattern", &pattern) || pattern == "" || len(pattern) > 256 || strings.ContainsAny(pattern, "/\\") ||
		!a.take("offset", &offset) || offset < 0 || !a.take("hidden", &hidden) || !a.take("case_sensitive", &sensitive) || len(a) != 0 {
		return p.Fail(p.Invalid, "搜索参数无效，请用 path 指定目录，pattern 仅匹配文件名")
	}
	if !sensitive {
		pattern = strings.ToLower(pattern)
		if query != "" {
			query = "(?i)" + query
		}
	}
	if _, err := path.Match(pattern, ""); err != nil {
		return p.Fail(p.Invalid, "文件名通配符无效")
	}
	if query != "" {
		re, err = regexp.Compile(query)
		if err != nil {
			return p.Fail(p.Invalid, "正则表达式无效：%v", err)
		}
	}
	return searchTree(ctx, root, pattern, re, offset, limit, hidden, sensitive)
}

type hit struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
}

func preview(b []byte) string {
	if len(b) <= 512 {
		return string(b)
	}
	n := 512
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return string(b[:n]) + "…"
}

func searchTree(ctx context.Context, root, pattern string, re *regexp.Regexp, offset, limit int, hidden, sensitive bool) p.Response {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	hits := []hit{}
	var visited, skipped, matched, size int
	more, partial := false, false
	budget := int64(64 << 20)
	// Reuse one bounded buffer per walk. Previews are copied into strings
	// before the next file is opened.
	var scratch []byte
	add := func(h hit) error {
		matched++
		if matched <= offset {
			return nil
		}
		b, _ := json.Marshal(h)
		if len(hits) >= limit || size+len(b) > 96<<10 {
			more = true
			return fs.SkipAll
		}
		hits = append(hits, h)
		size += len(b)
		return nil
	}
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil || visited >= 100000 {
			partial = true
			return fs.SkipAll
		}
		visited++
		if walkErr != nil {
			if name == root {
				return walkErr
			}
			skipped++
			return nil
		}
		if name == root {
			if !d.IsDir() {
				return errors.New("搜索起点必须是目录")
			}
			return nil
		}
		base := d.Name()
		if !hidden && strings.HasPrefix(base, ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if !sensitive {
			base = strings.ToLower(base)
		}
		if ok, _ := path.Match(pattern, base); !ok {
			return nil
		}
		rel, _ := filepath.Rel(root, name)
		if re == nil {
			return add(hit{Path: rel})
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
			skipped++
			return nil
		}
		if budget < info.Size() {
			partial = true
			return fs.SkipAll
		}
		budget -= info.Size()
		f, e := os.Open(name)
		if e != nil {
			skipped++
			return nil
		}
		if size := int(info.Size()); size > cap(scratch) {
			scratch = make([]byte, min(2<<20, max(size, 2*cap(scratch))))
		}
		n, e := io.ReadFull(f, scratch[:info.Size()])
		f.Close()
		// A file can shrink after stat. Only inspect the bytes actually read.
		data := scratch[:n]
		if (e != nil && e != io.EOF && e != io.ErrUnexpectedEOF) || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			skipped++
			return nil
		}
		line := 0
		for b := range bytes.Lines(data) {
			line++
			if ctx.Err() != nil {
				partial = true
				return fs.SkipAll
			}
			b = bytes.TrimSuffix(bytes.TrimSuffix(b, []byte{'\n'}), []byte{'\r'})
			if match := re.FindIndex(b); match != nil {
				text := preview(b)
				if match[0] > 384 {
					start := match[0] - 96
					for start > 0 && !utf8.RuneStart(b[start]) {
						start--
					}
					text = "…" + preview(b[start:])
				}
				if err := add(hit{rel, line, text}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return fileError(err)
	}
	return p.OK(map[string]any{"path": root, "matches": hits, "next_offset": offset + len(hits), "has_more": more, "partial": partial || skipped > 0, "skipped": skipped})
}

func linePage(ctx context.Context, path string, start, limit int) p.Response {
	if _, err := regularFile(path); err != nil {
		return fileError(err)
	}
	f, err := os.Open(path)
	if err != nil {
		return fileError(err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	lines := []string{}
	more := false
	size := 0
	for n := 1; scanner.Scan(); n++ {
		if ctx.Err() != nil {
			return fileError(ctx.Err())
		}
		if n < start {
			continue
		}
		if len(lines) >= limit {
			more = true
			break
		}
		b := scanner.Bytes()
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return p.Fail(p.Invalid, "请用 read_file 以 base64 读取二进制文件")
		}
		text := preview(b)
		encoded, _ := json.Marshal(text)
		if size+len(encoded) > 96<<10 {
			more = true
			break
		}
		size += len(encoded)
		lines = append(lines, text)
	}
	if err := scanner.Err(); err != nil {
		return p.Fail(p.Failure, "按行读取失败，请使用 read_file：%v", err)
	}
	return p.OK(map[string]any{"start_line": start, "lines": lines, "next_line": start + len(lines), "has_more": more})
}
