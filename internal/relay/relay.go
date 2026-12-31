// Package relay forwards bounded, opaque POST bodies to a single configured
// ra-host endpoint. It neither decodes messages nor opens client-selected URLs.
package relay

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	linkPath = "/v1/link"
	maxBlock = 1 << 20
)

var bearer = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// New validates the administrator's configuration once, before serving.
// Errors never include credentials or the original URL.
func New(origin, relayToken, originToken string) (http.Handler, error) {
	target, err := endpoint(origin)
	if err != nil {
		return nil, err
	}
	if len(relayToken) < 32 || len(originToken) < 32 || relayToken == originToken ||
		!bearer.MatchString(relayToken) || !bearer.MatchString(originToken) {
		return nil, errors.New("RA_RELAY_TOKEN 和 RA_ORIGIN_TOKEN 必须为不同的 Bearer 令牌，每个至少 32 字节")
	}

	// RoundTrip handles one HTTP exchange. No redirect following, cookies,
	// environment proxy, or transparent compression. Allow a 30s long poll.
	transport := &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  35 * time.Second,
		IdleConnTimeout:        60 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		DisableCompression:     true,
	}
	access := []byte("Bearer " + relayToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.IsAbs() || r.URL.Host != "" || r.URL.EscapedPath() != linkPath || r.URL.RawQuery != "" || r.URL.ForceQuery {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || subtle.ConstantTimeCompare([]byte(auth[0]), access) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if len(r.Header.Values("Content-Encoding")) != 0 || len(r.Header.Values("Upgrade")) != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.ContentLength > maxBlock {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBlock))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			} else {
				w.WriteHeader(http.StatusBadRequest)
			}
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		copyHeaders(req.Header, r.Header)
		req.Header.Set("Authorization", "Bearer "+originToken)
		req.Header["User-Agent"] = nil
		resp, err := transport.RoundTrip(req)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode/100 == 3 || resp.StatusCode >= 600 ||
			resp.ContentLength > maxBlock || len(resp.Header.Values("Content-Encoding")) != 0 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		// Buffer before committing the status. Oversized or truncated
		// responses must not appear to be valid partial messages.
		reply, err := io.ReadAll(io.LimitReader(resp.Body, maxBlock+1))
		if err != nil || len(reply) > maxBlock {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header()["Content-Type"] = nil // Disable sniffing when the origin omitted it.
		copyHeaders(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(reply)
	}), nil
}

func copyHeaders(dst, src http.Header) {
	for _, name := range []string{"Content-Type", "X-RA-Link", "X-RA-Action"} {
		for _, value := range src.Values(name) {
			dst.Add(name, value)
		}
	}
}

func endpoint(origin string) (string, error) {
	invalid := errors.New("上游必须为不含用户名、路径、查询或片段的 HTTPS 地址，仅 127.0.0.1 和 [::1] 可用 HTTP")
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" ||
		strings.ContainsAny(origin, "?#") || strings.HasSuffix(u.Host, ":") {
		return "", invalid
	}
	host := u.Host
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", invalid
		}
		host = strings.TrimSuffix(host, ":"+port)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "127.0.0.1" || host == "[::1]")) {
		return "", invalid
	}
	u.Path = linkPath
	return u.String(), nil
}
