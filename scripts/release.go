//go:build ignore

// From the repository root: go run ./scripts/release.go [-out dist]
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"remoteagent/internal/version"
)

type entry struct {
	source, name string
	mode         os.FileMode
}

func main() {
	out := flag.String("out", "dist", "发布目录")
	flag.Parse()
	if flag.NArg() != 0 || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := release(*out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func release(out string) error {
	docs, err := filepath.Glob("docs/*.md")
	if err != nil || len(docs) == 0 {
		return fmt.Errorf("未找到 docs/*.md，请在仓库根目录运行")
	}
	docs = append(docs, "README.md", "examples/host.json", "examples/controller.json", "workers/README.md")
	var sums strings.Builder
	var assets []map[string]any
	pack := func(name string, files []entry, write func(io.Writer, []entry) error) error {
		sum, err := archive(filepath.Join(out, name), files, write)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%x  %s\n", sum, name)
		if strings.HasPrefix(name, "remoteagent-") && strings.HasSuffix(name, "-amd64.zip") {
			info, err := os.Stat(filepath.Join(out, name))
			if err != nil {
				return err
			}
			assets = append(assets, map[string]any{"name": name, "size": info.Size(), "digest": fmt.Sprintf("sha256:%x", sum)})
		}
		fmt.Println(filepath.Join(out, name))
		return nil
	}
	license := entry{"LICENSE", "LICENSE", 0644}
	for _, target := range []string{"windows-amd64", "linux-amd64", "workers"} {
		files := []entry{license}
		if target == "workers" {
			// Bundle sources only. Never walk node_modules or local configuration.
			for _, name := range []string{
				"README.md", "package.json", "package-lock.json", "tsconfig.json",
				"cloudflare.config.ts", "src/index.ts", "src/device-hub.ts", "src/mcp.ts",
				"test/entry.test.mjs", "test/device-hub.test.mjs", "test/mcp.test.mjs",
			} {
				files = append(files, entry{filepath.Join("workers", name), name, 0644})
			}
			files = append(files, entry{"docs/mcp.md", "docs/mcp.md", 0644})
		} else {
			dir := filepath.Join(out, target)
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
			goos, arch, _ := strings.Cut(target, "-")
			binary := func(name string) entry {
				if goos == "windows" {
					name += ".exe"
				}
				// Set the archive mode explicitly even when building Linux on Windows.
				return entry{filepath.Join(dir, name), name, 0755}
			}
			args := []string{"build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-o", dir}
			for _, name := range []string{"remoteagent", "ractl", "ra-host", "ra-relay"} {
				args = append(args, "./cmd/"+name)
			}
			cmd := exec.Command("go", args...)
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+arch, "GOAMD64=v1")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("构建 %s 失败，%w", target, err)
			}
			notices, err := licenses(cmd.Env)
			if err != nil {
				return err
			}
			// A stable asset name keeps the one-line install independent of the version.
			hostFiles := append([]entry{binary("ra-host"), license}, notices...)
			if err := pack("ra-host-"+target+".tgz", hostFiles, writeHost); err != nil {
				return err
			}
			// Windows PowerShell can unpack ZIP files even without curl.exe or tar.exe.
			if goos == "windows" {
				if err := pack("ra-host-"+target+".zip", hostFiles, writeZip); err != nil {
					return err
				}
			}
			app := binary("remoteagent")
			if goos == "windows" {
				app.name = "RemoteAgent.exe"
			}
			files = append(files, notices...)
			for _, name := range docs {
				files = append(files, entry{name, filepath.ToSlash(name), 0644})
			}
			// Keep legacy names for scripts and the optional standalone relay.
			legacy := append([]entry{binary("ractl"), binary("ra-host"), binary("ra-relay")}, files...)
			if err := pack("remoteagent-cli-"+version.Current+"-"+target+".zip", legacy, writeZip); err != nil {
				return err
			}
			files = append([]entry{app}, files...)
		}
		name := fmt.Sprintf("remoteagent-%s-%s.zip", version.Current, target)
		if err := pack(name, files, writeZip); err != nil {
			return err
		}
	}
	tag := "v" + version.Current
	manifest := map[string]any{"tag_name": tag, "draft": false, "prerelease": false, "assets": assets}
	for field, ext := range map[string]string{"body": ".md", "body_en": ".en.md"} {
		notes, err := os.ReadFile(filepath.Join(".github", "release-notes", tag+ext))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		manifest[field] = string(notes)
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(out, "update.json"), data, 0644); err != nil {
		return err
	}
	fmt.Fprintf(&sums, "%x  update.json\n", sha256.Sum256(data))
	return os.WriteFile(filepath.Join(out, "SHA256SUMS"), []byte(sums.String()), 0644)
}

// Include notices for the selected platform only. Read the original files
// from the exact toolchain and module versions used to build the programs.
func licenses(env []string) ([]entry, error) {
	const format = "{{if and .Module (not .Module.Main)}}{{.Module.Path}}@{{.Module.Version}}\t{{.Module.Dir}}{{end}}"
	cmd := exec.Command("go", "list", "-mod=readonly", "-deps", "-f", format, "./cmd/...")
	cmd.Env = env
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	files := []entry{{filepath.Join(runtime.GOROOT(), "LICENSE"), "licenses/Go/LICENSE", 0644}}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	slices.Sort(lines)
	for _, line := range slices.Compact(lines) {
		id, dir, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		found := false
		names := []string{"LICENSE", "LICENSE.txt", "LICENSE.md", "COPYING", "NOTICE"}
		// This version publishes its author and MIT notice in the README.
		if id == "github.com/mattn/go-localereader@v0.0.1" {
			names = append(names, "README.md")
		}
		for _, name := range names {
			path := filepath.Join(dir, name)
			if _, err := os.Stat(path); err == nil {
				files = append(files, entry{path, "licenses/" + id + "/" + name, 0644})
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("未找到 %s 的许可文件", id)
		}
	}
	return files, nil
}

func archive(path string, files []entry, write func(io.Writer, []entry) error) ([]byte, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".release-*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	digest := sha256.New()
	if err := write(io.MultiWriter(f, digest), files); err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return nil, err
	}
	return digest.Sum(nil), nil
}

func writeHost(out io.Writer, files []entry) error {
	gz := gzip.NewWriter(out)
	t := tar.NewWriter(gz)
	for _, file := range files {
		info, err := os.Lstat(file.source)
		if err != nil {
			return err
		}
		if err := t.WriteHeader(&tar.Header{Name: "ra-bin/" + file.name, Mode: int64(file.mode), Size: info.Size()}); err != nil {
			return err
		}
		if err := file.copyTo(t); err != nil {
			return err
		}
	}
	if err := t.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func writeZip(out io.Writer, files []entry) error {
	z := zip.NewWriter(out)
	for _, file := range files {
		// A fixed ZIP epoch keeps the archive independent of local build times.
		h := &zip.FileHeader{Name: file.name, Method: zip.Deflate, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)}
		h.SetMode(file.mode)
		w, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		if err := file.copyTo(w); err != nil {
			return err
		}
	}
	return z.Close()
}

func (e entry) copyTo(out io.Writer) error {
	info, err := os.Lstat(e.source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("只允许打包普通文件 %s", e.source)
	}
	in, err := os.Open(e.source)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.Copy(out, in)
	return err
}
