// Package relay matches two online RemoteAgent participants using HTTPS.
package relay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	p "remoteagent/internal/protocol"
)

// Pairs joins two authenticated, live participants of an approved RemoteAgent
// session. It has no dialer, no upstream URL and no store of pending operations.
type Pairs struct {
	host, controller string
	signingKey       string
	rooms            map[string]bool
	until            time.Time
	mu               sync.Mutex
	waiting          map[*offer]struct{}
	live             map[string]*participant
	closed           bool
}

type offer struct {
	pair  string
	ctx   context.Context
	ready chan *participant
}

type participant struct {
	net.Conn
	pair, role, id   string
	stop             func()
	lease            *time.Timer
	reading, writing atomic.Bool
}

const (
	pairLimit = 64
	pollWait  = 12 * time.Second
	leaseTime = 45 * time.Second
	blockSize = 64 << 10
)

func NewPairs(controllerToken, hostToken string) (*Pairs, error) {
	if controllerToken == hostToken || !p.ValidRelayToken(controllerToken) || !p.ValidRelayToken(hostToken) {
		return nil, errors.New("RA_RELAY_TOKEN 和 RA_HOST_TOKEN 需要不同的 Bearer 令牌，每个 32 到 4096 字节")
	}
	return &Pairs{host: "Bearer " + hostToken, controller: "Bearer " + controllerToken, waiting: make(map[*offer]struct{}), live: make(map[string]*participant)}, nil
}

// NewScopedPairs accepts only role- and room-specific tickets issued by
// the pairing service. The signing key itself is never a bearer credential.
func NewScopedPairs(key string) (*Pairs, error) {
	if !p.ValidRelayToken(key) {
		return nil, errors.New("invalid RA_TICKET_KEY")
	}
	return &Pairs{signingKey: key, waiting: make(map[*offer]struct{}), live: make(map[string]*participant)}, nil
}

func (s *Pairs) expected(role, pair string) string {
	if s.signingKey != "" {
		mac := hmac.New(sha256.New, []byte(s.signingKey))
		mac.Write([]byte("ra3/" + role + "/" + pair))
		return "Bearer ra3." + pair + "." + hex.EncodeToString(mac.Sum(nil))
	}
	if role == "host" {
		return s.host
	}
	return s.controller
}

var pairID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (s *Pairs) Close() error {
	s.mu.Lock()
	s.closed = true
	for o := range s.waiting {
		delete(s.waiting, o)
		close(o.ready)
	}
	var stops []func()
	for _, side := range s.live {
		if side.role == "host" {
			stops = append(stops, side.stop)
		}
	}
	s.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
	return nil
}

// The match and the withdrawal of an offer are serialized. A cancellation
// racing a successful match closes both sides, including an unread response.
func (s *Pairs) wait(ctx context.Context, pair string) (*participant, int) {
	o := &offer{pair, ctx, make(chan *participant, 1)}
	s.mu.Lock()
	if s.closed || !s.permitted(pair) || len(s.waiting) >= pairLimit {
		s.mu.Unlock()
		return nil, http.StatusServiceUnavailable
	}
	s.waiting[o] = struct{}{}
	s.mu.Unlock()
	timer := time.NewTimer(pollWait)
	defer timer.Stop()
	select {
	case result := <-o.ready:
		if result == nil {
			return nil, http.StatusServiceUnavailable
		}
		return result, http.StatusCreated
	case <-timer.C:
	case <-ctx.Done():
	}
	s.mu.Lock()
	_, pending := s.waiting[o]
	delete(s.waiting, o)
	s.mu.Unlock()
	if !pending {
		if side := <-o.ready; side != nil {
			side.stop()
		}
	}
	return nil, http.StatusNoContent
}

func (s *Pairs) join(pair string) (*participant, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.permitted(pair) || len(s.live) >= 2*pairLimit {
		return nil, http.StatusServiceUnavailable
	}
	for o := range s.waiting {
		if o.pair != pair || o.ctx.Err() != nil {
			continue
		}
		delete(s.waiting, o)
		a, b := net.Pipe()
		h := &participant{Conn: a, id: p.NewID(), pair: pair, role: "host"}
		c := &participant{Conn: b, id: p.NewID(), pair: pair, role: "controller"}
		stop := sync.OnceFunc(func() {
			s.mu.Lock()
			delete(s.live, h.id)
			delete(s.live, c.id)
			h.lease.Stop()
			c.lease.Stop()
			s.mu.Unlock()
			h.Close()
			c.Close()
		})
		for _, side := range []*participant{h, c} {
			side.stop = stop
			side.lease = time.AfterFunc(leaseTime, stop)
			s.live[side.id] = side
		}
		o.ready <- h
		return c, http.StatusCreated
	}
	return nil, http.StatusServiceUnavailable
}

func (s *Pairs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.URL.IsAbs() || r.URL.Host != "" || r.URL.EscapedPath() != "/v2/link" || r.URL.RawQuery != "" || r.URL.ForceQuery {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	for _, key := range []string{"Authorization", "X-RA-Pair", "X-RA-Role", "X-RA-Action"} {
		if len(r.Header.Values(key)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	role, pair, action := r.Header.Get("X-RA-Role"), r.Header.Get("X-RA-Pair"), r.Header.Get("X-RA-Action")
	expected := s.expected(role, pair)
	if (role != "controller" && role != "host") || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(expected)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !pairID.MatchString(pair) ||
		len(r.Header.Values("Upgrade")) > 0 || len(r.Header.Values("Content-Encoding")) > 0 ||
		r.ContentLength > blockSize || action != "write" && r.ContentLength != 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if action == "open" {
		if len(r.Header.Values("X-RA-Link")) != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var side *participant
		var status int
		if role == "host" {
			side, status = s.wait(r.Context(), pair)
		} else {
			side, status = s.join(pair)
		}
		if side != nil {
			if r.Context().Err() != nil {
				side.stop()
				return
			}
			w.Header().Set("X-RA-Link", side.id)
		}
		w.WriteHeader(status)
		return
	}
	if len(r.Header.Values("X-RA-Link")) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	side := s.live[r.Header.Get("X-RA-Link")]
	s.mu.Unlock()
	if side == nil || side.pair != pair || side.role != role {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	side.exchange(w, r, action)
}

func (side *participant) exchange(w http.ResponseWriter, r *http.Request, action string) {
	var active *atomic.Bool
	switch action {
	case "close":
		side.stop()
		w.WriteHeader(http.StatusNoContent)
		return
	case "read":
		active = &side.reading
	case "write":
		active = &side.writing
	default:
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !active.CompareAndSwap(false, true) {
		w.WriteHeader(http.StatusConflict)
		return
	}
	defer active.Store(false)
	side.lease.Reset(leaseTime)
	cancel := context.AfterFunc(r.Context(), side.stop)
	defer cancel()
	if action == "write" {
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, blockSize))
		if e != nil || len(data) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = side.SetWriteDeadline(time.Now().Add(15 * time.Second))
		if _, e = side.Write(data); e != nil {
			side.stop()
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	buf := make([]byte, blockSize)
	_ = side.SetReadDeadline(time.Now().Add(pollWait))
	n, e := side.Read(buf)
	if n > 0 {
		w.Header().Set("Content-Type", "application/octet-stream")
		if _, err := w.Write(buf[:n]); err != nil {
			side.stop()
		}
		return
	}
	if timeout, ok := e.(net.Error); ok && timeout.Timeout() {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	side.stop()
	w.WriteHeader(http.StatusGone)
}
