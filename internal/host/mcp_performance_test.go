package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

func TestFastTailMatchesTail(t *testing.T) {
	for _, input := range []string{
		"", "\n", "\n\n", "a\nb\nc", "a\nb\nc\n", "\r\n\n\r\n",
		"old\n\x1b[31m世界\x1b[0m\r\n世界\n世界\nend",
		"abc\nabc\nskip\nabc\nabc\nend\n", "a\xffbc\n世界你好\n",
		"start\n" + string(bytes.Repeat([]byte("世"), 500)) + "\n",
	} {
		for _, filter := range []*regexp.Regexp{nil, regexp.MustCompile("abc|世界|end"), regexp.MustCompile("^$")} {
			for _, limit := range []int{1, 2, 40} {
				for _, budget := range []int{4, 9, 8192} {
					data := []byte(input)
					tail := summarizeLog(t.Context(), data, 31, "tail", filter, limit, 0, budget)
					fast, _ := fastTail(t.Context(), data, 31, filter, limit, budget)
					a, _ := json.Marshal(tail.Lines)
					b, _ := json.Marshal(fast.Lines)
					if !bytes.Equal(a, b) || tail.Truncated != fast.Truncated {
						t.Fatalf("input %q filter %v limit %d budget %d: tail %+v, fast %+v", input, filter, limit, budget, tail, fast)
					}
				}
			}
		}
	}
}

func TestGrepBufferReuse(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"a": "first hit\nsecond hit\n", "b": "hit", "c": "", "d": "hit\x00", "e": "hit\xff", "f": "最后 hit",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := searchTree(t.Context(), dir, "*", regexp.MustCompile("hit"), 0, 30, false, true)
	var got struct {
		Matches []hit
		Skipped int
	}
	if r.Error != nil || json.Unmarshal(r.Data, &got) != nil || got.Skipped != 2 || len(got.Matches) != 4 {
		t.Fatal(r.Error, string(r.Data))
	}
	for i, want := range []string{"first hit", "second hit", "hit", "最后 hit"} {
		if got.Matches[i].Text != want {
			t.Fatal(got)
		}
	}
}

func TestTailFixture(t *testing.T) {
	if os.Args[len(os.Args)-1] != "tail-fixture" {
		return
	}
	row := []byte("build package example/abcdef001\nbuild package example/abcdef002\n")
	data := bytes.Repeat(row, (4<<20)/len(row))
	copy(data, "needle")
	if _, err := os.Stdout.Write(data); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func tailFixture(t testing.TB) (*Engine, p.Request) {
	t.Helper()
	h := New(nil, nil, session.Defaults())
	t.Cleanup(h.Close)
	r := h.jobs.Do(t.Context(), mcpOwner, p.Request{Op: "start", Args: []string{os.Args[0], "-test.run=^TestTailFixture$", "--", "tail-fixture"}, CloseStdin: true})
	if r.Error != nil {
		t.Fatal(r.Error)
	}
	states, err := h.jobs.WaitTasks(t.Context(), mcpOwner, []string{r.TaskID}, true, 5000)
	if err != nil || !states[0].Done() || states[0].EndOffset != 4<<20 {
		t.Fatal(states, err)
	}
	return h, p.Request{ID: r.TaskID}
}

func TestFastTailSparseFilter(t *testing.T) {
	h, q := tailFixture(t)
	read := func() tailView {
		r := h.compactOutput(t.Context(), q, mcpArgs{"filter": json.RawMessage(`"needle"`)}, "fast_tail", 8192)
		var view tailView
		if r.Error != nil || json.Unmarshal(r.Data, &view) != nil {
			t.Fatal(r.Error, string(r.Data))
		}
		return view
	}
	if v := read(); len(v.Lines) != 1 || v.Lines[0].Offset != 0 || v.Truncated {
		t.Fatal(v)
	}
	q.Offset = 1
	if v := read(); len(v.Lines) != 0 || v.Truncated {
		t.Fatal(v)
	}
}

func BenchmarkLogTail(b *testing.B) {
	h, q := tailFixture(b)
	for _, mode := range []string{"tail", "fast_tail"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				r := h.compactOutput(b.Context(), q, mcpArgs{"lines": json.RawMessage("10")}, mode, 8192)
				if r.Error != nil || bytes.Count(r.Data, []byte(`"text":`)) != 10 {
					b.Fatal(r.Error, string(r.Data))
				}
			}
		})
	}
}

func BenchmarkGrep64MiB(b *testing.B) {
	dir := b.TempDir()
	data := bytes.Repeat([]byte("x"), 2<<20)
	for i := range 32 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%02d.txt", i)), data, 0600); err != nil {
			b.Fatal(err)
		}
	}
	re := regexp.MustCompile("needle")
	b.ReportAllocs()
	b.SetBytes(64 << 20)
	for b.Loop() {
		if r := searchTree(b.Context(), dir, "*.txt", re, 0, 30, false, true); r.Error != nil || !bytes.Contains(r.Data, []byte(`"partial":false`)) {
			b.Fatal(r.Error, string(r.Data))
		}
	}
}
