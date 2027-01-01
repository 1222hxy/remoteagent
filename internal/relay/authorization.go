package relay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

// SyncRooms fetches only opaque approved room IDs. The relay never receives
// pairing codes, the MCP device registry, or the two desktop identities.
func (s *Pairs) SyncRooms(ctx context.Context, origin string) error {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || s.signingKey == "" {
		return errors.New("RA_AUTH_ORIGIN must be a bare HTTPS origin")
	}
	mac := hmac.New(sha256.New, []byte(s.signingKey))
	mac.Write([]byte("ra3/rooms"))
	proof := hex.EncodeToString(mac.Sum(nil))
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	go func() {
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			req, _ := http.NewRequestWithContext(ctx, "POST", origin+"/v3/relay/rooms", nil)
			req.Header.Set("Authorization", "Bearer "+proof)
			res, err := client.Do(req)
			if err == nil {
				var rooms []string
				if res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&rooms) == nil && rooms != nil {
					s.applyRooms(rooms, time.Now().Add(90*time.Second))
				}
				res.Body.Close()
			}
			s.mu.Lock()
			expired := time.Now().After(s.until)
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			if expired {
				s.applyRooms(nil, time.Time{})
			}
			timer.Reset(10 * time.Second)
		}
	}()
	return nil
}

func (s *Pairs) applyRooms(list []string, until time.Time) {
	allowed := make(map[string]bool, len(list))
	for _, id := range list {
		if pairID.MatchString(id) {
			allowed[id] = true
		}
	}
	s.mu.Lock()
	s.rooms, s.until = allowed, until
	for o := range s.waiting {
		if !allowed[o.pair] {
			delete(s.waiting, o)
			close(o.ready)
		}
	}
	var stops []func()
	for _, p := range s.live {
		if p.role == "host" && !allowed[p.pair] {
			stops = append(stops, p.stop)
		}
	}
	s.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
}

// Must be checked under the same mutex as adding a waiting or live link.
func (s *Pairs) permitted(pair string) bool {
	return s.signingKey == "" || s.rooms[pair] && time.Now().Before(s.until)
}
