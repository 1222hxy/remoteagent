// Package identity binds a device to its public key, independently of its IP address.
package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Key struct {
	ID      string
	key     ed25519.PrivateKey
	mu      sync.Mutex
	cert    *tls.Certificate
	renewAt time.Time
}

func fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}
func ValidID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == sha256.Size && hex.EncodeToString(b) == id
}

// LoadOrCreate is called only by the local instance that holds the directory lock.
func LoadOrCreate(dir string) (*Key, error) {
	name := filepath.Join(dir, "identity.key")
	seed, err := os.ReadFile(name)
	if os.IsNotExist(err) {
		seed = make([]byte, ed25519.SeedSize)
		rand.Read(seed)
		f, e := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if e != nil {
			return nil, e
		}
		_, e = f.Write(seed)
		if e == nil {
			e = f.Sync()
		}
		if c := f.Close(); e == nil {
			e = c
		}
		if e != nil {
			return nil, e
		}
	} else if err != nil {
		return nil, err
	}
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("设备密钥无效，拒绝自动替换")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	return &Key{ID: fingerprint(priv.Public().(ed25519.PublicKey)), key: priv}, nil
}

// A long-running host and controller renew the TLS certificate, keeping the
// same device key and grants. A handshake can still hold the previous cert.
func (k *Key) certificate() (*tls.Certificate, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	if k.cert != nil && now.Before(k.renewAt) {
		return k.cert, nil
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "RemoteAgent " + k.ID[:12]}, NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, k.key.Public(), k.key)
	if err != nil {
		return nil, err
	}
	k.cert = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k.key}
	k.renewAt = tmpl.NotAfter.Add(-24 * time.Hour)
	return k.cert, nil
}

var ErrIdentity = errors.New("设备身份不匹配")

func Peer(cs tls.ConnectionState) (string, error) {
	if len(cs.PeerCertificates) != 1 {
		return "", ErrIdentity
	}
	cert := cs.PeerCertificates[0]
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		return "", ErrIdentity
	}
	now := time.Now()
	if now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
		return "", fmt.Errorf("%w：请检查两端时钟及证书有效期", ErrIdentity)
	}
	// TLS proves possession of this key. Authorization uses its fingerprint, never the CN.
	return fingerprint(pub), nil
}

func (k *Key) ServerTLS() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		return k.certificate()
	}, ClientAuth: tls.RequireAnyClientCert, SessionTicketsDisabled: true, VerifyConnection: func(cs tls.ConnectionState) error {
		_, err := Peer(cs)
		return err
	}}
}

func (k *Key) ClientTLS(pin string) *tls.Config {
	// Pin the out-of-band device key instead of trusting a DNS name or a relay CA.
	return &tls.Config{MinVersion: tls.VersionTLS13, GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		return k.certificate()
	}, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		got, err := Peer(cs)
		if err != nil {
			return err
		}
		if !ValidID(pin) || got != pin {
			return ErrIdentity
		}
		return nil
	}}
}
