package relay

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	accessToken = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hostToken   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestRelay(t *testing.T) {
	data := []byte{0, 255, 0, 128}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(body, data) || r.Method != "POST" || r.RequestURI != linkPath {
			t.Error("unexpected upstream request")
		}
		if r.Header.Get("Authorization") != "Bearer "+hostToken || r.Header.Get("X-RA-Link") != "abc" ||
			r.Header.Get("Cookie") != "" || r.Header.Get("Accept-Encoding") != "" || r.Header.Get("X-Forwarded-For") != "" {
			t.Error("unexpected upstream headers")
		}
		w.Header().Set("Set-Cookie", "private")
		w.Header().Set("X-RA-Action", "read")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusAccepted)
		w.Write(body)
	}))
	defer origin.Close()
	handler, err := New(origin.URL, accessToken, hostToken)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", linkPath, bytes.NewReader(data))
	r.Header.Set("Authorization", "Bearer "+accessToken)
	r.Header.Set("X-RA-Link", "abc")
	r.Header.Set("Cookie", "private")
	r.Header.Set("X-Forwarded-For", "untrusted")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("Set-Cookie") != "" ||
		w.Header().Get("X-RA-Action") != "read" || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatal("unexpected downstream response")
	}
}

func TestRejectedRequestsAndReplies(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("X-RA-Action") {
		case "redirect":
			w.Header().Set("Location", "/other")
			w.WriteHeader(http.StatusTemporaryRedirect)
		case "large":
			w.(http.Flusher).Flush() // No Content-Length.
			w.Write(make([]byte, maxBlock+1))
		default:
			t.Error("rejected request reached the origin")
		}
	}))
	defer origin.Close()
	handler, err := New(origin.URL, accessToken, hostToken)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, token, action string
		size, want                  int
	}{
		{"CONNECT", linkPath, accessToken, "", 0, 405},
		{"POST", "/other", accessToken, "", 0, 404},
		{"POST", linkPath + "?dest=other", accessToken, "", 0, 404},
		{"POST", linkPath, hostToken, "", 0, 401},
		{"POST", linkPath, accessToken, "", maxBlock + 1, 413},
		{"POST", linkPath, accessToken, "redirect", 0, 502},
		{"POST", linkPath, accessToken, "large", 0, 502},
	} {
		r := httptest.NewRequest(tc.method, tc.path, bytes.NewReader(make([]byte, tc.size)))
		r.ContentLength = -1 // Exercise the streaming limit independently of the declared size.
		r.Header.Set("Authorization", "Bearer "+tc.token)
		r.Header.Set("X-RA-Action", tc.action)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.want || w.Body.Len() != 0 || w.Header().Get("Location") != "" {
			t.Errorf("%s %s %s returned %d, want empty %d", tc.method, tc.path, tc.action, w.Code, tc.want)
		}
	}
}

func TestInvalidConfiguration(t *testing.T) {
	for _, origin := range []string{"http://localhost", "http://0.0.0.0", "https://host/path", "https://host?", "https://user:" + hostToken + "@host"} {
		if _, err := New(origin, accessToken, hostToken); err == nil || strings.Contains(err.Error(), hostToken) {
			t.Fatal("unsafe origin validation")
		}
	}
	for _, token := range []string{"short", accessToken, hostToken + "\n"} {
		if _, err := New("http://[::1]:9845", accessToken, token); err == nil {
			t.Fatal("invalid origin token was accepted")
		}
	}
}
