//go:build ignore

// From the repository root: go run ./scripts/release.go [-out dist]
package main

import (
	"archive/zip"
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	for _, target := range []string{"windows-amd64", "linux-amd64", "workers"} {
		var files []entry
		if target == "workers" {
			// Bundle sources only. Never walk node_modules or local configuration.
			for _, name := range []string{
				"README.md", "package.json", "package-lock.json", "tsconfig.json",
				"wrangler.jsonc", "src/index.ts", "test/entry.test.mjs",
			} {
				files = append(files, entry{filepath.Join("workers", name), name, 0644})
			}
		} else {
			dir := filepath.Join(out, target)
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
			goos, arch, _ := strings.Cut(target, "-")
			args := []string{"build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-o", dir}
			for _, name := range []string{"ractl", "ra-host", "ra-relay"} {
				args = append(args, "./cmd/"+name)
				if goos == "windows" {
					name += ".exe"
				}
				// Set the archive mode explicitly even when building Linux on Windows.
				files = append(files, entry{filepath.Join(dir, name), name, 0755})
			}
			cmd := exec.Command("go", args...)
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+arch, "GOAMD64=v1")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("构建 %s 失败，%w", target, err)
			}
			for _, name := range docs {
				files = append(files, entry{name, filepath.ToSlash(name), 0644})
			}
		}
		name := fmt.Sprintf("remoteagent-%s-%s.zip", version.Current, target)
		sum, err := archive(filepath.Join(out, name), files)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%x  %s\n", sum, name)
		fmt.Println(filepath.Join(out, name))
	}
	return os.WriteFile(filepath.Join(out, "SHA256SUMS"), []byte(sums.String()), 0644)
}

func archive(path string, files []entry) ([]byte, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".release-*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	digest := sha256.New()
	z := zip.NewWriter(io.MultiWriter(f, digest))
	for _, file := range files {
		if err := file.add(z); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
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

func (e entry) add(z *zip.Writer) error {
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
	// A fixed ZIP epoch keeps the archive independent of local build times.
	h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)}
	h.SetMode(e.mode)
	out, err := z.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return err
}
