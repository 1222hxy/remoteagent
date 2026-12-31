package relay

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
)

func TestMatchRequiresBothRolesAndSamePair(t *testing.T) {
	clientToken, hostToken := p.NewID(), p.NewID()
	broker, err := NewPairs(clientToken, hostToken)
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()

	open := func(role, pair, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v2/link", nil)
		r.Header.Set("X-RA-Action", "open")
		r.Header.Set("X-RA-Pair", pair)
		r.Header.Set("X-RA-Role", role)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		broker.ServeHTTP(w, r)
		return w
	}
	pair := strings.Repeat("a", 64)
	if open("controller", pair, hostToken).Code != 401 || open("controller", pair, clientToken).Code != 503 {
		t.Fatal("wrong role or absent host was accepted")
	}
	joined := make(chan *httptest.ResponseRecorder, 1)
	go func() { joined <- open("host", pair, hostToken) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		broker.mu.Lock()
		ready := len(broker.waiting) == 1
		broker.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("host registration timed out")
		}
		time.Sleep(time.Millisecond)
	}
	if open("controller", strings.Repeat("b", 64), clientToken).Code != 503 {
		t.Fatal("cross-pair match")
	}
	client := open("controller", pair, clientToken)
	host := <-joined
	if client.Code != 201 || host.Code != 201 || client.Header().Get("X-RA-Link") == host.Header().Get("X-RA-Link") {
		t.Fatal("expected two private handles for one live match")
	}
	if open("controller", pair, clientToken).Code != 503 {
		t.Fatal("reused a matched connection")
	}
}
