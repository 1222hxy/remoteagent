package cloud

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"remoteagent/internal/config"
)

const DefaultMCP = "https://ra.cocoseek.xyz/mcp"

var ErrPairCode = errors.New("invalid or expired pairing code")
var sixDigits = regexp.MustCompile("^[0-9]{6}$")

// Enroll a new device. Only the digest of its independent key goes to the
// enrollment endpoint. Never send a code to a redirect or retry a lost reply.
func Enroll(ctx context.Context, code string) (name, token string, err error) {
	return enroll(ctx, strings.TrimSuffix(DefaultMCP, "/mcp"), code)
}

func enroll(ctx context.Context, base, code string) (string, string, error) {
	if !sixDigits.MatchString(code) {
		return "", "", ErrPairCode
	}
	if err := config.ValidateRelayURL(base, true); err != nil {
		return "", "", err
	}
	var key [32]byte
	rand.Read(key[:])
	token := "ra_device_" + hex.EncodeToString(key[:])
	digest := sha256.Sum256([]byte(token))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v2/pair", nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+code)
	req.Header.Set("X-RA-Device-Key", hex.EncodeToString(digest[:]))
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return "", "", ErrPairCode
	}
	var grant struct {
		Name string `json:"name"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&grant) != nil || !config.ValidName(grant.Name) {
		return "", "", errors.New("device enrollment failed: " + res.Status)
	}
	return grant.Name, token, nil
}
