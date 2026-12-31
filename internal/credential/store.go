// Package credential keeps opt-in TUI credentials separate from device
// records, command arguments and the environment inherited by hosted jobs.
package credential

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	p "remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

const prefix = "RA_TUI_SECRET_"

func Scope(role, kind, endpoint, peer string) string {
	return strings.Join([]string{role, kind, endpoint, peer}, "\x00")
}

func Saved(ref string) bool {
	id, ok := strings.CutPrefix(ref, prefix)
	return ok && p.ValidID(id)
}

func Save(dir, scope, token string) (string, error) {
	if dir == "" || scope == "" || !p.ValidRelayToken(token) {
		return "", errors.New("invalid credential")
	}
	ref := prefix + strings.ToUpper(p.NewID())
	data, err := protect([]byte(scope + "\n" + token))
	if err != nil {
		return "", err
	}
	if err = store.Replace(filepath.Join(dir, ref+".secret"), data); err != nil {
		return "", err
	}
	return ref, nil
}

func Load(dir, scope, ref string) string {
	if !Saved(ref) {
		return os.Getenv(ref)
	}
	if dir == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, ref+".secret"))
	if err != nil || len(raw) == 0 || len(raw) > 65536 {
		return ""
	}
	data, err := unprotect(raw)
	if err != nil {
		return ""
	}
	bound, token, ok := strings.Cut(string(data), "\n")
	if !ok || bound != scope || !p.ValidRelayToken(token) {
		return ""
	}
	return token
}

func Remove(dir, ref string) error {
	if !Saved(ref) || dir == "" {
		return nil
	}
	err := os.Remove(filepath.Join(dir, ref+".secret"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
