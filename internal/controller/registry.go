// Package controller coordinates CLI calls from one local user. A single
// process owns the registry and its network clients for each private directory.
package controller

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/credential"
	"remoteagent/internal/discovery"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/routing"
	"remoteagent/internal/store"
)

type device struct {
	cfg    config.Device
	router *routing.Router
	// Probe state is guarded by Manager.mu.
	nextProbe time.Time
	probing   bool
	backoff   time.Duration
}
type Manager struct {
	key            *identity.Key
	cfg            config.Controller
	dir            string
	cfgFile        string
	mu             sync.Mutex
	adding         map[string]string // Aliases and pins reserved during pairing.
	devices        map[string]*device
	history        journal
	discovered     []discovery.Candidate
	discoveryError string
	scanning       chan struct{}
	lastUsed       time.Time
	started        time.Time
	calls          int
	resident       bool
	shutdown       context.CancelFunc
}

func New(dir, file string, cfg config.Controller, cancel context.CancelFunc) (*Manager, error) {
	key, e := identity.LoadOrCreate(dir)
	if e != nil {
		return nil, e
	}
	m := &Manager{key: key, dir: dir, cfg: cfg, cfgFile: file, devices: make(map[string]*device), adding: make(map[string]string), lastUsed: time.Now(), started: time.Now(), resident: cfg.Manager.Mode == "resident", shutdown: cancel}
	var list []config.Device
	if e := store.Load(filepath.Join(dir, "devices.json"), &list); e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	for _, d := range list {
		if err := m.available(d); err != nil {
			return nil, err
		}
		router, e := routing.NewIn(dir, cfg, d, key)
		if e != nil {
			return nil, e
		}
		m.devices[d.Name] = &device{cfg: d, router: router}
	}
	if e := m.history.open(dir); e != nil {
		return nil, e
	}
	return m, nil
}

func (m *Manager) available(d config.Device) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if _, ok := m.devices[d.Name]; ok {
		return fmt.Errorf("别名 %s 已存在", d.Name)
	}
	for name, pin := range m.adding {
		if name == d.Name || pin == d.Pin {
			return fmt.Errorf("设备或别名正在登记中")
		}
	}
	for name, dev := range m.devices {
		if dev.cfg.Pin == d.Pin {
			return fmt.Errorf("设备已登记为 %s，请用 route set 添加通道", name)
		}
	}
	return nil
}

func (m *Manager) list() []config.Device {
	ds := make([]config.Device, 0, len(m.devices))
	for _, d := range m.devices {
		ds = append(ds, d.cfg)
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i].Name < ds[j].Name })
	return ds
}

// update requires m.mu. The caller closes the displaced router after unlocking.
func (m *Manager) update(name string, d *device) (*device, error) {
	prev := m.devices[name]
	if d == nil {
		delete(m.devices, name)
	} else {
		m.devices[name] = d
	}
	if e := store.Save(filepath.Join(m.dir, "devices.json"), m.list()); e != nil {
		if prev == nil {
			delete(m.devices, name)
		} else {
			m.devices[name] = prev
		}
		return d, e
	}
	if prev != nil {
		for _, old := range prev.cfg.Routes {
			if credential.Saved(old.TokenEnv) && (d == nil || !slices.ContainsFunc(d.cfg.Routes, func(r config.Route) bool { return r.TokenEnv == old.TokenEnv })) {
				_ = credential.Remove(m.dir, old.TokenEnv)
			}
		}
	}
	return prev, nil
}

func (m *Manager) add(ctx context.Context, q control.Command) p.Response {
	d := config.Device{Name: q.Device, Pin: q.Pin, Routes: []config.Route{q.Route}}
	if q.Action == "desktop-add" {
		if !q.Route.AutoLAN || !identity.ValidID(q.Pin) || len(q.Routes) == 0 {
			return p.Fail(p.Invalid, "invalid desktop enrollment")
		}
		d.Routes = append(d.Routes, q.Routes...)
		m.mu.Lock()
		prev := m.devices[d.Name]
		m.mu.Unlock()
		if prev != nil {
			return m.modify(q)
		}
	}
	var code string
	if q.Action == "pair" {
		fp, secret, e := identity.ParseCode(q.Value)
		if e != nil {
			return p.Fail(p.Invalid, "请使用完整的一次性配对码")
		}
		d.Pin = fp
		code = secret
	}
	// Reserve only this alias and pin, never a network-wide pairing lock.
	m.mu.Lock()
	if err := m.available(d); err != nil {
		m.mu.Unlock()
		return p.Fail(p.Invalid, "%v", err)
	}
	m.adding[d.Name] = d.Pin
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.adding, d.Name)
		m.mu.Unlock()
	}()
	router, e := routing.NewIn(m.dir, m.cfg, d, m.key)
	if e != nil {
		return p.Fail(p.Invalid, "%v", e)
	}
	out := p.OK(d)
	if code != "" {
		res := router.Pair(ctx, code)
		if res.Error != nil {
			router.Close()
			return res
		}
		out.Route, out.Mode = res.Route, res.Mode
	}
	m.mu.Lock()
	displaced, e := m.update(d.Name, &device{cfg: d, router: router})
	m.mu.Unlock()
	if displaced != nil {
		displaced.router.Close()
	}
	if e != nil {
		return p.Fail(p.Failure, "保存失败，请先在目标机核对授权：%v", e)
	}
	return out
}
func (m *Manager) modify(q control.Command) p.Response {
	m.mu.Lock()
	var displaced *device
	defer func() {
		m.mu.Unlock()
		if displaced != nil {
			displaced.router.Close()
		}
	}()
	old := m.devices[q.Device]
	if old == nil {
		return p.Fail(p.Missing, "设备未登记")
	}
	if q.Pin != "" && q.Pin != old.cfg.Pin {
		return p.Fail(p.Conflict, "设备身份已更改，请重新选择设备")
	}
	d := old.cfg
	d.Routes = slices.Clone(d.Routes)
	switch q.Action {
	case "remove":
		var err error
		if displaced, err = m.update(d.Name, nil); err != nil {
			return p.Fail(p.Failure, "%v", err)
		}
		return p.OK("已移除本地记录。要撤销授权，请在目标机执行 ra-host revoke。")
	case "desktop-add":
		if len(d.Routes) == 0 || !d.Routes[0].AutoLAN {
			return p.Fail(p.Conflict, "不能覆盖手动通道")
		}
		keep := slices.DeleteFunc(d.Routes, func(r config.Route) bool { return r.AutoLAN || r.Kind == "workers" || r.Kind == "webapi" })
		d.Routes = append(append([]config.Route{q.Route}, q.Routes...), keep...)
		d.Mode = "auto"
	case "route-set":
		d.Routes = slices.DeleteFunc(d.Routes, func(r config.Route) bool { return r.Kind == q.Route.Kind })
		d.Routes = append(d.Routes, q.Route)
	case "route-remove":
		d.Routes = slices.DeleteFunc(d.Routes, func(r config.Route) bool { return r.Kind == q.Value })
	case "route-lock":
		d.Mode = q.Value
	}
	r, err := routing.NewIn(m.dir, m.cfg, d, m.key)
	if err != nil {
		return p.Fail(p.Invalid, "%v", err)
	}
	if displaced, err = m.update(d.Name, &device{cfg: d, router: r}); err != nil {
		return p.Fail(p.Failure, "%v", err)
	}
	return p.OK(d)
}

func (m *Manager) scan(ctx context.Context) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.scanning != nil {
		return m.scanning
	}
	done := make(chan struct{})
	m.scanning = done
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		found, err := discovery.Browse(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.discovered = found
		m.scanning = nil
		m.discoveryError = ""
		if err != nil {
			m.discoveryError = err.Error()
		}
	}()
	return done
}

func (m *Manager) Handle(ctx context.Context, q control.Command) p.Response {
	if q.Config != "" && q.Config != m.cfgFile {
		return p.Fail(p.Conflict, "正在使用另一份主控配置，请先用 manager stop 停止原进程，或指定不同的 --home")
	}
	m.mu.Lock()
	m.calls++
	item := m.devices[q.Device]
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.calls--
		m.lastUsed = time.Now()
		m.mu.Unlock()
	}()
	switch q.Action {
	case "id":
		return p.OK(m.key.ID)
	case "stop":
		time.AfterFunc(150*time.Millisecond, m.shutdown)
		return p.OK("正在停止本机连接管理进程，目标机上已启动的任务保持不变")
	case "status", "resident":
		m.mu.Lock()
		defer m.mu.Unlock()
		if q.Action == "resident" {
			m.resident = q.Value == "true"
		}
		return p.OK(map[string]any{"running": true, "resident": m.resident, "pid": os.Getpid(), "devices": len(m.devices), "config": m.cfgFile, "started": m.started.UTC(), "idle_timeout": m.cfg.Manager.Idle})
	case "invite":
		token, e := m.key.Invite(q.Pin)
		if e != nil {
			return p.Fail(p.Invalid, "%v", e)
		}
		return p.OK(token)
	case "devices":
		m.mu.Lock()
		defer m.mu.Unlock()
		registered := m.list()
		known := make(map[string]bool, len(registered))
		for _, d := range registered {
			known[d.Pin] = true
		}
		candidates := make([]discovery.Candidate, 0, len(m.discovered))
		for _, candidate := range m.discovered {
			if !known[candidate.Fingerprint] {
				candidates = append(candidates, candidate)
			}
		}
		return p.OK(map[string]any{"devices": registered, "discovered": candidates, "discovering": m.scanning != nil, "discovery_error": m.discoveryError})
	case "discover":
		select {
		case <-m.scan(ctx):
		case <-ctx.Done():
			return p.Fail(p.Unreachable, "已取消发现")
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.discoveryError != "" {
			return p.Fail(p.Unreachable, "%s", m.discoveryError)
		}
		return p.OK(m.discovered)
	case "pair", "add", "desktop-add":
		// Leave room for separate direct and relay checks before the one
		// request carrying the pairing code.
		timeout, _ := time.ParseDuration(m.cfg.Routing.Timeout)
		ctx, cancel := context.WithTimeout(ctx, 2*timeout+15*time.Second)
		defer cancel()
		return m.add(ctx, q)
	case "remove", "route-set", "route-remove", "route-lock":
		return m.modify(q)
	case "requests":
		return p.OK(m.history.list(q.Device))
	}
	if item == nil {
		return p.Fail(p.Missing, "未登记目标设备 %q", q.Device)
	}
	// An interactive selection can outlive the registration of this alias.
	if q.Pin != "" && q.Pin != item.cfg.Pin {
		return p.Fail(p.Conflict, "设备指纹已变更，请重新选择设备并核对身份")
	}
	switch q.Action {
	case "show":
		return p.OK(item.cfg)
	case "route-status":
		return item.router.Status(ctx)
	case "remote":
		if q.Call.Op == "read" && q.Call.Offset == -1 {
			q.Call.Offset = m.history.cursor(item.cfg, q.Call.ID)
		}
		return m.call(ctx, item, q.Call)
	}
	return p.Fail(p.Invalid, "未知本机操作")
}

func (m *Manager) call(ctx context.Context, item *device, q p.Request) p.Response {
	if q.Op == "pair" {
		return p.Fail(p.Invalid, "请从设备管理入口配对")
	}
	if q.Mutating() {
		if q.RequestID == "" {
			q.RequestID = p.NewID()
		}
		if !p.ValidID(q.RequestID) {
			return p.Fail(p.Invalid, "请求编号需要 32 位十六进制字符串")
		}
	}
	// New input always refers to one particular previous sequence number. CLI
	// requests that already supplied an explicit sequence never get renumbered.
	if (q.Op == "input" || q.Op == "eof" || q.Op == "resize" || q.Op == "interrupt") && q.Seq == 0 {
		s := item.router.Call(ctx, p.Request{Op: "status", ID: q.ID})
		if s.Error != nil {
			s.Device = item.cfg.Name
			return s
		}
		if s.Status == nil {
			return p.Fail(p.Failure, "缺少会话信息")
		}
		q.Seq = s.LastInput + 1
	}
	if q.Mutating() {
		if err := m.history.begin(item.cfg, q); err != nil {
			return p.Fail(p.Failure, "未提交：%v", err)
		}
	}
	res := item.router.Call(ctx, q)
	res.Device = item.cfg.Name
	res.RequestID = q.RequestID
	if err := m.history.record(item.cfg, q, res); err != nil {
		if res.Error == nil {
			res.Error = &p.Fault{Code: p.Failure, Message: "操作已提交，但本地读取位置保存失败，请核对结果后再操作"}
		}
	}
	return res
}
