package host

import (
	"context"
	"os"
	"testing"
	"time"

	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/session"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--hold-input" {
		// Keep stdin open without consuming any bytes. Bound the child even
		// if a regression prevents the parent from killing it.
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestBlockedInputAndStartReceipt(t *testing.T) {
	dir := t.TempDir()
	key, err := identity.LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	grants, err := identity.Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := grants.Set(key.ID, true); err != nil {
		t.Fatal(err)
	}
	h := New(key, grants, session.Defaults())
	defer h.Close()
	start := p.Request{Version: p.Version, Op: "start", RequestID: p.NewID(), Args: []string{os.Args[0], "--hold-input"}}
	job := h.call(t.Context(), key.ID, start)
	if job.Status == nil || job.State != "running" {
		t.Fatalf("start failed: %+v", job)
	}
	h.collect(time.Now().Add(time.Hour))
	if again := h.call(t.Context(), key.ID, start); again.Status == nil || again.ID() != job.ID() {
		t.Fatal("the running job lost its start receipt")
	}
	// Pipe sizes vary. Stop as soon as the first write hits backpressure.
	q := p.Request{Version: p.Version, Op: "input", ID: job.ID(), Input: make([]byte, p.MaxInput)}
	for q.Seq = 1; q.Seq <= 32; q.Seq++ {
		q.RequestID = p.NewID()
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		res := h.call(ctx, key.ID, q)
		cancel()
		if res.Error == nil {
			continue
		}
		if res.Error.Code != p.Unknown || res.Status == nil || res.LastInput != q.Seq {
			t.Fatalf("blocked input was not accounted for: %+v", res)
		}
		q.RequestID = p.NewID()
		if retry := h.call(t.Context(), key.ID, q); retry.Error == nil || retry.Error.Code != p.Conflict {
			t.Fatal("a possibly delivered prefix could be replayed")
		}
		return
	}
	t.Fatal("failed to fill the child process pipe")
}
