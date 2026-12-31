package identity

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOneUsePairingAndRevocation(t *testing.T) {
	dir := t.TempDir()
	h, e := LoadOrCreate(dir)
	if e != nil {
		t.Fatal(e)
	}
	c, e := LoadOrCreate(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	g, e := Open(dir, h)
	if e != nil {
		t.Fatal(e)
	}
	code, e := g.Issue()
	if e != nil {
		t.Fatal(e)
	}
	pin, secret, e := ParseCode(code)
	if e != nil || pin != h.ID {
		t.Fatal("host binding")
	}
	for range maxFailures {
		if g.Pair(c.ID, "wrong") == nil {
			t.Fatal("wrong code accepted")
		}
	}
	if g.Pair(c.ID, secret) == nil {
		t.Fatal("attempts not limited")
	}
	code, _ = g.Issue()
	_, secret, _ = ParseCode(code)
	g.state.Expires = time.Now().Unix() - 1
	if g.Pair(c.ID, secret) == nil {
		t.Fatal("expired code accepted")
	}
	code, _ = g.Issue()
	_, secret, _ = ParseCode(code)
	invite, e := c.Invite(h.ID)
	if e != nil {
		t.Fatal(e)
	}
	for name, accept := range map[string]func() error{
		"pair":   func() error { return g.Pair(c.ID, secret) },
		"invite": func() error { _, e := g.Accept(invite); return e },
	} {
		var n atomic.Int32
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() {
				if accept() == nil {
					n.Add(1)
				}
			})
		}
		wg.Wait()
		if n.Load() != 1 || !g.Contains(c.ID) {
			t.Fatalf("%s consumed %d times", name, n.Load())
		}
		if e := g.Set(c.ID, false); e != nil {
			t.Fatal(e)
		}
		g, e = Open(dir, h)
		if e != nil {
			t.Fatal(e)
		}
		if g.Contains(c.ID) || accept() == nil {
			t.Fatalf("revoked grant restored by %s", name)
		}
	}
}
