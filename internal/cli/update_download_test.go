package cli

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestParallelUpdate(t *testing.T) {
	data := bytes.Repeat([]byte("分片 abcde\n"), 350000)
	var running, peak atomic.Int32
	var resumed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := running.Add(1)
		defer running.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		var start, end int
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil || start > end || end >= len(data) {
			w.WriteHeader(400)
			return
		}
		time.Sleep(5 * time.Millisecond)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
		w.WriteHeader(206)
		if start == 0 {
			w.Write(data[:32768])
			return
		}
		if start == 32768 {
			resumed.Store(true)
		}
		w.Write(data[start : end+1])
	}))
	defer srv.Close()
	var last int64
	got, err := downloadUpdate(t.Context(), srv.Client(), srv.URL, int64(len(data)), func(n, total int64) {
		if n < last || n > total || total != int64(len(data)) {
			t.Error("invalid progress", n, last, total)
		}
		last = n
	})
	if err != nil || !bytes.Equal(got, data) || !resumed.Load() || last != int64(len(data)) || peak.Load() < 2 || peak.Load() > updateWorkers {
		t.Fatal(err, resumed.Load(), last, peak.Load())
	}
}

func TestUpdateFallbackAndBadRange(t *testing.T) {
	data := bytes.Repeat([]byte("x"), updateChunk+1)
	var bad atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bad.Load() {
			w.Header().Set("Content-Range", "bytes 0-0/1")
			w.WriteHeader(206)
			w.Write([]byte("x"))
			return
		}
		w.Write(data)
	}))
	defer srv.Close()
	b, err := downloadUpdate(t.Context(), srv.Client(), srv.URL, int64(len(data)), nil)
	if err != nil || !bytes.Equal(b, data) {
		t.Fatal(err)
	}
	bad.Store(true)
	if _, err := downloadUpdate(t.Context(), srv.Client(), srv.URL, int64(len(data)), nil); err == nil {
		t.Fatal("incorrect range accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := downloadUpdate(ctx, srv.Client(), srv.URL, int64(len(data)), nil); err == nil {
		t.Fatal("ignored cancellation")
	}
}
