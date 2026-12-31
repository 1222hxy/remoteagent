package identity

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

const grantTTL = 10 * time.Minute
const maxFailures = 5

var ErrRejected = errors.New("授权无效、已使用或已过期")

type grantFile struct {
	Allowed  []string         `json:"allowed"`
	CodeHash []byte           `json:"code_hash,omitempty"`
	Expires  int64            `json:"expires,omitempty"`
	Failures int              `json:"failures,omitempty"`
	Consumed map[string]int64 `json:"consumed,omitempty"`
}
type Grants struct {
	mu    sync.RWMutex
	path  string
	key   *Key
	state grantFile
}

func Open(dir string, k *Key) (*Grants, error) {
	g := &Grants{path: filepath.Join(dir, "grants.json"), key: k}
	err := store.Load(g.path, &g.state)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return g, nil
}
func (g *Grants) Contains(peer string) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return slices.Contains(g.state.Allowed, peer)
}
func (g *Grants) List() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return slices.Clone(g.state.Allowed)
}
func (g *Grants) save(st grantFile) error {
	if err := store.Save(g.path, st); err != nil {
		return err
	}
	g.state = st
	return nil
}
func add(st grantFile, id string) grantFile {
	if !slices.Contains(st.Allowed, id) {
		st.Allowed = append(slices.Clone(st.Allowed), id)
	}
	return st
}
func (g *Grants) Set(peer string, allow bool) error {
	if !ValidID(peer) {
		return ErrIdentity
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.state
	if allow {
		return g.save(add(st, peer))
	}
	st.Allowed = slices.DeleteFunc(slices.Clone(st.Allowed), func(id string) bool { return id == peer })
	return g.save(st)
}

// Issue returns an out-of-band secret containing the expected host fingerprint.
// Only the hash is kept. Generating a new code invalidates the previous one.
func (g *Grants) Issue() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.state
	secret := protocol.NewID()
	hash := sha256.Sum256([]byte(secret))
	st.CodeHash = hash[:]
	st.Expires = time.Now().Add(grantTTL).Unix()
	st.Failures = 0
	return "RA1." + g.key.ID + "." + secret, g.save(st)
}
func ParseCode(code string) (pin, secret string, err error) {
	p := strings.Split(strings.TrimSpace(code), ".")
	if len(p) != 3 || p[0] != "RA1" || !ValidID(p[1]) || !protocol.ValidID(p[2]) {
		return "", "", ErrRejected
	}
	return p[1], p[2], nil
}
func (g *Grants) Pair(peer, secret string) error {
	if !ValidID(peer) {
		return ErrIdentity
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.state
	if st.Expires <= time.Now().Unix() || st.Failures >= maxFailures || len(st.CodeHash) == 0 {
		return ErrRejected
	}
	hash := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(hash[:], st.CodeHash) != 1 {
		st.Failures++
		if err := g.save(st); err != nil {
			return err
		}
		return ErrRejected
	}
	st.CodeHash = nil
	st.Expires = 0
	st.Failures = 0
	return g.save(add(st, peer))
}

type invitation struct {
	Target  string `json:"target"`
	Public  []byte `json:"public"`
	Expires int64  `json:"expires"`
	Nonce   string `json:"nonce"`
}

var raw = base64.RawURLEncoding

// Invite must be transported via an existing trusted channel. Its signer has
// no authority on the remote computer until the local owner explicitly accepts.
func (k *Key) Invite(host string) (string, error) {
	if !ValidID(host) {
		return "", ErrIdentity
	}
	data, err := json.Marshal(invitation{host, k.key.Public().(ed25519.PublicKey), time.Now().Add(grantTTL).Unix(), protocol.NewID()})
	if err != nil {
		return "", err
	}
	payload := "RAI1." + raw.EncodeToString(data)
	return payload + "." + raw.EncodeToString(ed25519.Sign(k.key, []byte(payload))), nil
}
func (g *Grants) Accept(token string) (string, error) {
	if len(token) > 2048 {
		return "", ErrRejected
	}
	p := strings.Split(strings.TrimSpace(token), ".")
	if len(p) != 3 || p[0] != "RAI1" {
		return "", ErrRejected
	}
	data, e := raw.DecodeString(p[1])
	sig, se := raw.DecodeString(p[2])
	var iv invitation
	if e != nil || se != nil || store.Decode(data, &iv) != nil || len(iv.Public) != ed25519.PublicKeySize || !protocol.ValidID(iv.Nonce) || iv.Target != g.key.ID || !ed25519.Verify(iv.Public, []byte(p[0]+"."+p[1]), sig) {
		return "", ErrRejected
	}
	id := fingerprint(iv.Public)
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.state
	now := time.Now().Unix()
	if iv.Expires <= now || iv.Expires > now+int64(grantTTL/time.Second)+60 {
		return "", ErrRejected
	}
	hash := sha256.Sum256(data)
	ref := hex.EncodeToString(hash[:])
	if _, ok := st.Consumed[ref]; ok {
		return "", ErrRejected
	}
	m := map[string]int64{ref: iv.Expires}
	for v, t := range st.Consumed {
		if t > now {
			m[v] = t
		}
	}
	st.Consumed = m
	return id, g.save(add(st, id))
}
