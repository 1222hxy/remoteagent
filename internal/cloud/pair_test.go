package cloud

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnroll(t *testing.T) {
	var digest string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.RequestURI() != "/v2/pair" || r.ContentLength != 0 {
			t.Error("unexpected enrollment request")
		}
		switch r.Header.Get("Authorization") {
		case "Bearer 000123":
			digest = r.Header.Get("X-RA-Device-Key")
			fmt.Fprint(w, `{"name":"pc-a714c0de"}`)
		case "Bearer 333333":
			http.Redirect(w, r, "/should-not-follow", 307)
		case "Bearer 123456":
			w.WriteHeader(401)
		default:
			t.Error("bad code format sent")
		}
	}))
	defer srv.Close()
	name, token, err := enroll(t.Context(), srv.URL, "000123")
	if err != nil || name != "pc-a714c0de" || !strings.HasPrefix(token, "ra_device_") || len(token) != 74 {
		t.Fatal("invalid grant", err)
	}
	sum := sha256.Sum256([]byte(token))
	if digest != hex.EncodeToString(sum[:]) {
		t.Fatal("credential digest mismatch")
	}
	for _, code := range []string{"123456", "12345", "abcdef", "1234567", "123\n45"} {
		if _, key, err := enroll(t.Context(), srv.URL, code); !errors.Is(err, ErrPairCode) || key != "" {
			t.Fatal("bad code accepted")
		}
	}
	if _, key, err := enroll(t.Context(), srv.URL, "333333"); err == nil || key != "" {
		t.Fatal("redirect accepted")
	}
}
