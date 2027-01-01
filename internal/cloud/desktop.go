package cloud

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/credential"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

const DesktopURL = "https://ra.cocoseek.xyz"

type Desk struct {
	account                 Account
	base, self, proof, code string
	client                  *http.Client
}

type grant struct {
	Hosts     []Candidate
	Name      string
	Code      string
	Peer      string
	Token     string
	Address   string
	Server    string
	Secondary string
}

func NewDesk(id string) *Desk {
	secret := make([]byte, 32)
	rand.Read(secret)
	return &Desk{base: DesktopURL, self: id, proof: hex.EncodeToString(secret), client: &http.Client{
		Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (d *Desk) post(ctx context.Context, op, peer, addr string) (grant, error) {
	var result grant
	req, err := http.NewRequestWithContext(ctx, "POST", d.base+"/v3/pair/"+op, nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Authorization", "Bearer "+d.account.Token)
	req.Header.Set("X-RA-Session", d.proof)
	req.Header.Set("X-RA-ID", d.self)
	if d.code != "" {
		req.Header.Set("X-RA-Code", d.code)
	}
	if peer != "" {
		req.Header.Set("X-RA-Peer", peer)
	}
	if addr != "" {
		req.Header.Set("X-RA-LAN", addr)
	}
	res, err := d.client.Do(req)
	if err != nil {
		return result, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
		err = json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&result)
	case 202:
		if op != "poll" {
			return result, errors.New("unexpected pairing response")
		}
	case 401, 403:
		return result, errors.New("设备已被撤销或尚未登录，请重新登录 / Sign in again")
	case 410:
		return result, errors.New("配对码已失效或已被使用 / Code expired or already used")
	case 429:
		return result, errors.New("操作过于频繁，请稍后重试 / Too many attempts")
	default:
		return result, fmt.Errorf("配对服务 / Pairing service HTTP %d", res.StatusCode)
	}
	return result, err
}

func (d *Desk) wait(ctx context.Context) (grant, error) {
	for {
		g, e := d.post(ctx, "poll", "", "")
		if e != nil {
			return grant{}, e
		}
		if g.Peer != "" {
			if !identity.ValidID(g.Peer) || g.Peer == d.self || !p.ValidRelayToken(g.Token) {
				return grant{}, errors.New("invalid peer grant")
			}
			return g, nil
		}
		select {
		case <-ctx.Done():
			return grant{}, ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
	}
}

// Compare a local digest of both pinned identities on the two screens.
func checkID(host, controller string) string {
	sum := sha256.Sum256([]byte("remoteagent/confirm/" + host + "/" + controller))
	s := strings.ToUpper(hex.EncodeToString(sum[:6]))
	return s[:4] + "-" + s[4:8] + "-" + s[8:]
}

type Enrollment struct {
	Owner  string         `json:"owner"`
	Peer   string         `json:"peer"`
	Routes []config.Route `json:"routes"`
}

func (e Enrollment) remove(dir string) {
	for _, r := range e.Routes {
		_ = credential.Remove(dir, r.TokenEnv)
	}
}

func (d *Desk) save(dir, role string, g grant) (Enrollment, error) {
	e := Enrollment{Peer: g.Peer, Owner: d.account.Name}
	add := func(kind, url, token string) error {
		r := config.Route{Kind: kind, Relay: url, TokenEnv: "RA_PENDING"}
		if err := r.Validate(); err != nil {
			return err
		}
		ref, err := credential.Save(dir, credential.Scope(role, kind, url, g.Peer), token)
		if err != nil {
			return err
		}
		r.TokenEnv = ref
		e.Routes = append(e.Routes, r)
		return nil
	}
	if err := add("workers", d.base, g.Token); err != nil {
		return Enrollment{}, err
	}
	if g.Server != "" {
		if err := add("webapi", g.Server, g.Secondary); err != nil {
			e.remove(dir)
			return Enrollment{}, err
		}
	}
	return e, nil
}

func (e Enrollment) Tokens(dir string) (map[string]string, error) {
	tokens := map[string]string{}
	for _, r := range e.Routes {
		if !credential.Saved(r.TokenEnv) || r.Validate() != nil || r.Relay == "" {
			return nil, errors.New("invalid saved relay")
		}
		value := credential.Load(dir, credential.Scope("host", r.Kind, r.Relay, e.Peer), r.TokenEnv)
		if !p.ValidRelayToken(value) {
			return nil, errors.New("无法读取中转凭据 / Cannot read relay credentials")
		}
		tokens[r.TokenEnv] = value
	}
	return tokens, nil
}

type Prompt struct {
	Account Account
	Show    func(code string)
	Confirm func(check string) bool
}

// Host is called only while the host instance lock is held. Resuming a
// profile must never recreate a grant that the operator has revoked.
func (d *Desk) Host(ctx context.Context, dir string, grants *identity.Grants, addr string, fresh bool, prompt Prompt) (Enrollment, error) {
	d.account = prompt.Account
	if d.account.Token == "" {
		return Enrollment{}, errors.New("请先运行 RemoteAgent login")
	}
	path := filepath.Join(dir, "desktop.json")
	var old Enrollment
	err := store.Load(path, &old)
	if err != nil && !os.IsNotExist(err) {
		return Enrollment{}, err
	}
	if err == nil && !fresh && old.Owner == d.account.Name && grants.Contains(old.Peer) && len(old.Routes) > 0 {
		return old, nil
	}
	ctx, stop := context.WithTimeout(ctx, 3*time.Minute)
	defer stop()
	start, err := d.post(ctx, "new", "", "")
	if err != nil {
		return Enrollment{}, err
	}
	if !sixDigits.MatchString(start.Code) {
		return Enrollment{}, errors.New("invalid pairing code")
	}
	d.code = start.Code
	done := false
	defer func() {
		if !done {
			clean, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = d.post(clean, "cancel", "", "")
		}
	}()
	prompt.Show(d.code)
	g, err := d.wait(ctx)
	if err != nil {
		return Enrollment{}, err
	}
	if !prompt.Confirm(checkID(d.self, g.Peer)) || ctx.Err() != nil {
		return Enrollment{}, errors.New("未授权 / Pairing declined")
	}
	e, err := d.save(dir, "host", g)
	if err != nil {
		return Enrollment{}, err
	}
	had := grants.Contains(g.Peer)
	if !had {
		err = grants.Set(g.Peer, true)
	}
	if err == nil {
		err = store.Save(path, e)
	}
	if err != nil {
		if !had {
			_ = grants.Set(g.Peer, false)
		}
		e.remove(dir)
		return Enrollment{}, err
	}
	if _, err = d.post(ctx, "approve", g.Peer, addr); err != nil {
		if !had {
			_ = grants.Set(g.Peer, false)
		}
		if old.Peer != "" {
			_ = store.Save(path, old)
		} else {
			_ = os.Remove(path)
		}
		e.remove(dir)
		return Enrollment{}, err
	}
	done = true
	old.remove(dir)
	return e, nil
}

type Send func(context.Context, control.Command) p.Response

func PairDesktop(ctx context.Context, dir, name, code string, send Send, show func(string)) p.Response {
	if !config.ValidName(name) || !sixDigits.MatchString(code) {
		return p.Fail(p.Invalid, "请检查设备别名和六位配对码 / Invalid alias or code")
	}
	r := send(ctx, control.Command{Action: "id"})
	if r.Error != nil {
		return r
	}
	var id string
	if json.Unmarshal(r.Data, &id) != nil || !identity.ValidID(id) {
		return p.Fail(p.Invalid, "invalid controller identity")
	}
	d, err := accountDesk(dir, id)
	if err != nil {
		return p.Fail(p.Denied, "%v", err)
	}
	return d.join(ctx, dir, name, code, send, show)
}

func (d *Desk) join(ctx context.Context, dir, name, code string, send Send, show func(string)) p.Response {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	d.code = code
	claim, err := d.post(ctx, "claim", "", "")
	if err != nil {
		return p.Fail(p.Unreachable, "%v", err)
	}
	if !identity.ValidID(claim.Peer) || claim.Peer == d.self {
		return p.Fail(p.Denied, "invalid host")
	}
	// A new cloud login may keep the same local identity. Preserve the alias
	// and refresh only automatic profiles, never manually maintained routes.
	devices := send(ctx, control.Command{Action: "devices"})
	if devices.Error != nil {
		return devices
	}
	var local struct{ Devices []config.Device }
	if json.Unmarshal(devices.Data, &local) != nil {
		return p.Fail(p.Failure, "invalid device registry")
	}
	for _, device := range local.Devices {
		if device.Pin == claim.Peer {
			if len(device.Routes) == 0 || !device.Routes[0].AutoLAN {
				return p.Fail(p.Conflict, "此设备已使用手动通道登记 / Already configured manually")
			}
			name = device.Name
			break
		}
	}
	for _, device := range local.Devices {
		if device.Name == name && device.Pin != claim.Peer {
			return p.Fail(p.Conflict, "设备别名已存在 / Alias already in use")
		}
	}
	show(checkID(claim.Peer, d.self))
	g, err := d.wait(ctx)
	if err != nil {
		return p.Fail(p.Unreachable, "%v", err)
	}
	if g.Peer != claim.Peer {
		return p.Fail(p.Denied, "设备身份已变化")
	}
	e, err := d.save(dir, "controller", g)
	if err != nil {
		return p.Fail(p.Failure, "%v", err)
	}
	direct := config.Route{Kind: "lan", AutoLAN: true}
	if config.PrivateAddress(g.Address) {
		direct.Address = g.Address
	}
	res := send(ctx, control.Command{Action: "desktop-add", Device: name, Pin: e.Peer, Route: direct, Routes: e.Routes})
	if res.Error != nil && res.Error.Code != p.Unreachable {
		e.remove(dir)
	}
	res.Device = name
	return res
}
