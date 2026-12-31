// Package controller coordinates CLI calls from one local user. A single
// process owns the registry and its network clients for each private directory.
package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/discovery"
	"remoteagent/internal/identity"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/routing"
	"remoteagent/internal/store"
	"remoteagent/internal/transport"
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
	adding         sync.Mutex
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
	m := &Manager{key: key, dir: dir, cfg: cfg, cfgFile: file, devices: make(map[string]*device), lastUsed: time.Now(), started: time.Now(), resident: cfg.Manager.Mode == "resident", shutdown: cancel}
	var list []config.Device
	if e := store.Load(filepath.Join(dir, "devices.json"), &list); e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	for _, d := range list {
		if err := m.available(d); err != nil {
			return nil, err
		}
		router, e := routing.New(cfg, d, key)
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

// update requires m.mu. Save the new registry before retiring a live client.
func (m *Manager) update(name string, d *device) error {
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
		if d != nil {
			d.router.Close()
		}
		return e
	}
	if prev != nil {
		prev.router.Close()
	}
	return nil
}

func (m *Manager) add(ctx context.Context, q control.Command) p.Response {
	d := config.Device{Name: q.Device, Pin: q.Pin, Routes: []config.Route{q.Route}}
	var code string
	if q.Action == "pair" {
		fp, secret, e := identity.ParseCode(q.Value)
		if e != nil {
			return p.Fail(p.Invalid, "请使用完整的一次性配对码")
		}
		d.Pin = fp
		code = secret
	}
	// Serialize new aliases without blocking a running terminal while a
	// different device is offline. Other registry changes never add a pin.
	m.adding.Lock()
	defer m.adding.Unlock()
	m.mu.Lock()
	err := m.available(d)
	m.mu.Unlock()
	if err != nil {
		return p.Fail(p.Invalid, "%v", err)
	}
	router, e := routing.New(m.cfg, d, m.key)
	if e != nil {
		return p.Fail(p.Invalid, "%v", e)
	}
	if code != "" {
		cl, e := transport.NewClient(m.key, d.Pin, q.Route)
		if e != nil {
			return p.Fail(p.Invalid, "%v", e)
		}
		defer cl.Close()
		res, e := cl.Call(ctx, p.Request{Op: "pair", Code: code})
		if e != nil {
			if errors.Is(e, identity.ErrIdentity) {
				return p.Fail(p.Denied, "拒绝向指纹不匹配的目标机发送配对码")
			}
			return p.Fail(p.Unreachable, "配对回执未收到。请在目标机上执行 ra-host peers 核对后再试。")
		}
		if res.Error != nil {
			return res
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.update(d.Name, &device{cfg: d, router: router}); e != nil {
		return p.Fail(p.Failure, "保存失败，请先在目标机核对授权：%v", e)
	}
	return p.OK(d)
}
func (m *Manager) modify(q control.Command) p.Response {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.devices[q.Device]
	if old == nil {
		return p.Fail(p.Missing, "设备未登记")
	}
	d := old.cfg
	d.Routes = slices.Clone(d.Routes)
	switch q.Action {
	case "remove":
		if err := m.update(d.Name, nil); err != nil {
			return p.Fail(p.Failure, "%v", err)
		}
		return p.OK("已移除本地记录。要撤销授权，请在目标机执行 ra-host revoke。")
	case "route-set":
		d.Routes = slices.DeleteFunc(d.Routes, func(r config.Route) bool { return r.Kind == q.Route.Kind })
		d.Routes = append(d.Routes, q.Route)
	case "route-remove":
		d.Routes = slices.DeleteFunc(d.Routes, func(r config.Route) bool { return r.Kind == q.Value })
	case "route-lock":
		d.Mode = q.Value
	}
	r, err := routing.New(m.cfg, d, m.key)
	if err != nil {
		return p.Fail(p.Invalid, "%v", err)
	}
	if err = m.update(d.Name, &device{cfg: d, router: r}); err != nil {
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
	case "pair", "add":
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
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
