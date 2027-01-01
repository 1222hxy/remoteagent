package cloud

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"remoteagent/internal/config"
	"remoteagent/internal/credential"
	"remoteagent/internal/store"
)

// The quick-MCP profile is also the per-installation cloud login. Loading
// this key alone never starts the MCP server or enables remote commands.
type Account struct {
	Quick    bool   `json:"quick"`
	Kind     string `json:"kind"`
	Endpoint string `json:"endpoint"`
	Name     string `json:"name"`
	Ref      string `json:"credential"`
	Token    string `json:"-"`
}

func (a Account) scope() string { return credential.Scope("host", "mcp", DesktopURL, a.Name) }
func LoadAccount(dir string) (Account, error) {
	var a Account
	if err := store.Load(filepath.Join(dir, "host-quick-mcp.json"), &a); err != nil {
		return Account{}, err
	}
	if a.Quick && a.Kind == "mcp" && a.Endpoint == DesktopURL && config.ValidName(a.Name) && credential.Saved(a.Ref) {
		a.Token = credential.Load(dir, a.scope(), a.Ref)
		if strings.HasPrefix(a.Token, "ra_device_") && len(a.Token) == 74 {
			return a, nil
		}
	}
	return Account{}, errors.New("无法读取设备登录，请重新登录 / Invalid saved device login")
}

func Login(ctx context.Context, dir, code string) (Account, error) {
	old, _ := LoadAccount(dir)
	name, token, err := Enroll(ctx, code)
	if err != nil {
		return Account{}, err
	}
	a := Account{Quick: true, Kind: "mcp", Endpoint: DesktopURL, Name: name, Token: token}
	a.Ref, err = credential.Save(dir, a.scope(), token)
	if err != nil {
		return Account{}, err
	}
	if err = store.Save(filepath.Join(dir, "host-quick-mcp.json"), a); err != nil {
		_ = credential.Remove(dir, a.Ref)
		return Account{}, err
	}
	if old.Ref != "" {
		_ = credential.Remove(dir, old.Ref)
	}
	return a, nil
}

func accountDesk(dir, id string) (*Desk, error) {
	a, err := LoadAccount(dir)
	if os.IsNotExist(err) {
		return nil, errors.New("请先运行 RemoteAgent login / Sign in first")
	}
	if err != nil {
		return nil, err
	}
	d := NewDesk(id)
	d.account = a
	return d, nil
}

type Candidate struct {
	Name string
	Code string
}

func Waiting(ctx context.Context, dir string) ([]Candidate, error) {
	d, err := accountDesk(dir, strings.Repeat("0", 64))
	if err != nil {
		return nil, err
	}
	r, err := d.post(ctx, "list", "", "")
	if err != nil {
		return nil, err
	}
	for _, h := range r.Hosts {
		if !config.ValidName(h.Name) || !sixDigits.MatchString(h.Code) {
			return nil, errors.New("invalid host list")
		}
	}
	return r.Hosts, nil
}
