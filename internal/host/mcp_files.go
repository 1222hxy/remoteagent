package host

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/tools"
)

const fileChunk = 64 << 10

func validPath(s string) bool {
	return s != "" && !strings.ContainsRune(s, 0) && len(s) <= 4096
}

func fileError(err error) p.Response {
	return p.Fail(tools.ErrorCode(err), "%v", err)
}

func (h *Engine) fileTool(ctx context.Context, id, tool string, a mcpArgs) p.Response {
	var path string
	if tool == "list_files" {
		path = "."
	}
	var offset int64
	if !a.take("path", &path) || !validPath(path) {
		return p.Fail(p.Invalid, "文件路径无效")
	}
	if tool != "manage_file" && (!a.take("offset", &offset) || offset < 0) {
		return p.Fail(p.Invalid, "偏移量无效")
	}
	q := p.Request{Op: tool, RequestID: id, Dir: path, Offset: offset}
	encoding := "utf8"
	if tool == "read_file" || tool == "write_file" {
		if !a.take("encoding", &encoding) || (encoding != "utf8" && encoding != "base64") {
			return p.Fail(p.Invalid, "编码应为 utf8 或 base64")
		}
	}
	switch tool {
	case "list_files":
		limit := 50
		if !a.take("limit", &limit) || limit < 1 || limit > 100 || len(a) != 0 {
			return p.Fail(p.Invalid, "无效的目录分页参数")
		}
		return listFiles(path, offset, limit)
	case "read_file":
		limit := fileChunk
		if encoding == "utf8" {
			limit = 16 << 10
		}
		length := limit
		if !a.take("length", &length) || length < 1 || length > limit || len(a) != 0 {
			return p.Fail(p.Invalid, "读取长度应在 1 到 %d 字节之间", limit)
		}
		return readFile(path, encoding, offset, length, false)
	case "write_file":
		var data string
		if _, present := a["total_bytes"]; present {
			if !a.take("total_bytes", &q.TotalBytes) || q.TotalBytes < 0 {
				return p.Fail(p.Invalid, "总字节数无效")
			}
			q.Action = "progress"
		}
		if a["data"] == nil || !a.take("data", &data) || !a.take("overwrite", &q.Confirm) || len(a) != 0 || (offset > 0 && q.Confirm) {
			return p.Fail(p.Invalid, "需要 data，只有首块可以指定覆盖")
		}
		if encoding == "base64" {
			var err error
			q.Input, err = base64.StdEncoding.Strict().DecodeString(data)
			if err != nil {
				return p.Fail(p.Invalid, "无效的 Base64 数据")
			}
		} else {
			q.Input = []byte(data)
		}
		if q.Action == "progress" && q.TotalBytes-offset < int64(len(q.Input)) {
			return p.Fail(p.Invalid, "写入范围超过总字节数")
		}
		if len(q.Input) > fileChunk {
			return p.Fail(p.Invalid, "单块不能超过 64 KiB")
		}
	case "manage_file":
		if !a.take("action", &q.Action) {
			return p.Fail(p.Invalid, "文件操作无效")
		}
		switch q.Action {
		case "mkdir", "delete":
		case "move":
			if !a.take("destination", &q.Name) || !validPath(q.Name) {
				return p.Fail(p.Invalid, "需要目标路径")
			}
		default:
			return p.Fail(p.Invalid, "文件操作无效")
		}
		if len(a) != 0 || filepath.Base(path) == "." || filepath.Base(path) == ".." {
			return p.Fail(p.Invalid, "文件操作参数无效")
		}
	}
	return h.withReceipt(ctx, mcpOwner, q, func() p.Response {
		h.fileWrite.Lock()
		defer h.fileWrite.Unlock()
		if ctx.Err() != nil {
			return p.Fail(p.Unreachable, "文件操作已取消")
		}
		if tool == "write_file" {
			return writeFile(path, offset, q.Input, q.Confirm, q.Action == "progress", q.TotalBytes)
		}
		var err error
		switch q.Action {
		case "mkdir":
			err = os.Mkdir(path, 0700)
		case "delete":
			err = os.Remove(path)
		case "move":
			err = moveNew(path, q.Name)
		}
		if err != nil {
			return fileError(err)
		}
		return p.OK(map[string]any{"action": q.Action, "path": path, "destination": q.Name})
	})
}

func listFiles(path string, offset int64, limit int) p.Response {
	entries, err := os.ReadDir(path)
	if err != nil {
		return fileError(err)
	}
	start := min(offset, int64(len(entries)))
	end := min(start+int64(limit), int64(len(entries)))
	rows := make([]map[string]any, 0, end-start)
	for _, entry := range entries[start:end] {
		row := map[string]any{"name": entry.Name(), "directory": entry.IsDir(), "symlink": entry.Type()&os.ModeSymlink != 0}
		if info, err := entry.Info(); err == nil {
			row["size"] = info.Size()
			row["modified"] = info.ModTime().UTC().Format(time.RFC3339Nano)
		} else {
			row["error"] = err.Error()
		}
		rows = append(rows, row)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fileError(err)
	}
	return p.OK(map[string]any{"path": abs, "entries": rows, "next_offset": end, "total": len(entries), "has_more": end < int64(len(entries))})
}

func regularFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("仅支持普通文件，请检查路径或符号链接")
	}
	return info, err
}

func readFile(path, encoding string, offset int64, length int, textOnly bool) p.Response {
	info, err := regularFile(path)
	if err != nil {
		return fileError(err)
	}
	if offset > info.Size() {
		return p.Fail(p.Invalid, "偏移量超过文件长度")
	}
	f, err := os.Open(path)
	if err != nil {
		return fileError(err)
	}
	defer f.Close()
	data := make([]byte, length)
	n, err := f.ReadAt(data, offset)
	if err != nil && err != io.EOF {
		return fileError(err)
	}
	data = data[:n]
	var content string
	if encoding == "utf8" {
		// Leave a trailing partial character for the next byte range.
		if offset+int64(n) < info.Size() {
			for i := max(0, n-3); i < n; i++ {
				if utf8.RuneStart(data[i]) && !utf8.FullRune(data[i:]) {
					data = data[:i]
					break
				}
			}
		}
		if (n > 0 && len(data) == 0) || !utf8.Valid(data) {
			return p.Fail(p.Invalid, "无法读取完整 UTF-8 字符，请调整范围或使用 base64")
		}
		content = string(data)
		if textOnly && strings.ContainsRune(content, 0) {
			return p.Fail(p.Invalid, "请用 read_file 读取二进制文件")
		}
	} else {
		content = base64.StdEncoding.EncodeToString(data)
	}
	next := offset + int64(len(data))
	return p.OK(map[string]any{"path": path, "encoding": encoding, "data": content, "size": info.Size(), "offset": offset, "next_offset": next, "progress_percent": progressPercent(next, info.Size()), "eof": next >= info.Size() || err == io.EOF})
}

func writeFile(path string, offset int64, data []byte, overwrite, progress bool, total int64) p.Response {
	if offset > 0 {
		info, err := regularFile(path)
		if err != nil {
			return fileError(err)
		}
		if info.Size() != offset {
			return p.Fail(p.Conflict, "续传偏移量与当前文件长度 %d 不一致", info.Size())
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return fileError(err)
		}
		_, err = f.Write(data)
		if err = errors.Join(err, f.Close()); err != nil {
			return fileError(err)
		}
	} else {
		// Stage the first chunk beside the destination. A failed write never
		// truncates the previous file. A normal upload never replaces it.
		if overwrite {
			if _, err := regularFile(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fileError(err)
			}
		}
		f, err := os.CreateTemp(filepath.Dir(path), ".ra-upload-*")
		if err != nil {
			return fileError(err)
		}
		temp := f.Name()
		defer os.Remove(temp)
		_, err = f.Write(data)
		if err = errors.Join(err, f.Close()); err != nil {
			return fileError(err)
		}
		if overwrite {
			err = os.Rename(temp, path)
		} else {
			err = moveNew(temp, path)
		}
		if err != nil {
			return fileError(err)
		}
	}
	next := offset + int64(len(data))
	res := map[string]any{"path": path, "written": len(data), "next_offset": next}
	if progress {
		res["total_bytes"] = total
		res["progress_percent"] = progressPercent(next, total)
		res["complete"] = next == total
	}
	return p.OK(res)
}

func progressPercent(next, total int64) float64 {
	if total == 0 || next >= total {
		return 100
	}
	return min(99.99, float64(int(10000*float64(next)/float64(total)))/100)
}
