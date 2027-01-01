package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestScopedRoomAuthorization(t *testing.T) {
	s, err := NewScopedPairs(strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	room := strings.Repeat("b", 64)
	request := func(token string) int {
		r := httptest.NewRequest("POST", "/v2/link", nil)
		r.Header.Set("Authorization", token)
		r.Header.Set("X-RA-Role", "controller")
		r.Header.Set("X-RA-Action", "open")
		r.Header.Set("X-RA-Pair", room)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	if request(s.expected("host", room)) != 401 || request(s.expected("controller", strings.Repeat("c", 64))) != 401 {
		t.Fatal("accepted foreign grant")
	}
	if request(s.expected("controller", room)) != 503 {
		t.Fatal("room without owner approval")
	}
	if _, status := s.wait(t.Context(), room); status != 503 {
		t.Fatal("waiting without approval")
	}
	s.applyRooms([]string{room}, time.Now().Add(time.Minute))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	received := make(chan *participant, 1)
	go func() { side, _ := s.wait(ctx, room); received <- side }()
	var client *participant
	for ctx.Err() == nil {
		client, _ = s.join(room)
		if client != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if client == nil || <-received == nil {
		t.Fatal("approved room did not match")
	}
	s.applyRooms(nil, time.Now().Add(time.Minute))
	if _, err = client.Read(make([]byte, 1)); err == nil {
		t.Fatal("session survived revocation")
	}
	if _, status := s.wait(ctx, room); status != http.StatusServiceUnavailable {
		t.Fatal("revoked room reopened")
	}
	s.applyRooms([]string{room}, time.Now().Add(-time.Second))
	if _, status := s.wait(ctx, room); status != 503 {
		t.Fatal("expired snapshot accepted")
	}
}
