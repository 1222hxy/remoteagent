// Package discovery advertises and browses only RemoteAgent's opt-in LAN
// service. All DNS-SD data is untrusted. Pairing must verify the fingerprint.
package discovery

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/grandcat/zeroconf"

	"remoteagent/internal/identity"
)

const service = "_remoteagent._tcp"

type Candidate struct {
	Fingerprint string   `json:"fingerprint"`
	Addresses   []string `json:"addresses"`
}

// Never expose the machine's hostname or user-supplied device alias.
func instance(id string, port int) string { return "ra-" + id[:24] + "-" + strconv.Itoa(port) }

// A nil bind is used for browsing. Never pass an empty interface list to
// zeroconf: that would silently fall back to every multicast interface.
func interfaces(bind net.IP) ([]net.Interface, []string, error) {
	all, err := net.Interfaces()
	if err != nil {
		return nil, nil, err
	}
	var selected []net.Interface
	var ips []string
	for _, nic := range all {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagMulticast == 0 || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := nic.Addrs()
		if err != nil {
			continue
		}
		before := len(ips)
		for _, a := range addrs {
			addr, ok := a.(*net.IPNet)
			if !ok || !addr.IP.IsPrivate() {
				continue
			}
			if bind != nil && !bind.IsUnspecified() && !bind.Equal(addr.IP) {
				continue
			}
			if bind.To4() != nil && addr.IP.To4() == nil {
				continue
			}
			ips = append(ips, addr.IP.String())
		}
		if len(ips) > before {
			selected = append(selected, nic)
		}
	}
	if len(selected) == 0 {
		return nil, nil, errors.New("没有与监听地址匹配且支持组播的私网接口")
	}
	return selected, ips, nil
}

// Advertise requires an actual listener address, including the assigned port.
func Advertise(addr net.Addr, id string) (func(), error) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || tcp == nil || tcp.Port < 1 || tcp.Port > 65535 || tcp.Zone != "" || (!tcp.IP.IsPrivate() && !tcp.IP.IsUnspecified()) || !identity.ValidID(id) {
		return nil, errors.New("局域网公告需要有效的设备指纹、私网或通配监听地址和 TCP 端口")
	}
	nics, ips, err := interfaces(tcp.IP)
	if err != nil {
		return nil, err
	}
	name := instance(id, tcp.Port)
	server, err := zeroconf.RegisterProxy(name, service, "local", tcp.Port, name, ips, []string{"v=1", "fp=" + id}, nics)
	if err != nil {
		return nil, err
	}
	return sync.OnceFunc(server.Shutdown), nil
}

type candidates map[string]map[string]struct{}

func (c candidates) add(e *zeroconf.ServiceEntry) {
	if e == nil || e.Service != service || e.Domain != "local" || e.TTL == 0 || e.Port < 1 || e.Port > 65535 ||
		len(e.Text) != 2 || e.Text[0] != "v=1" || len(e.Text[1]) != 67 {
		return
	}
	id, ok := strings.CutPrefix(e.Text[1], "fp=")
	if !ok || !identity.ValidID(id) || e.Instance != instance(id, e.Port) || e.HostName != e.Instance+".local." {
		return
	}
	for _, ips := range [][]net.IP{e.AddrIPv4, e.AddrIPv6} {
		for _, ip := range ips {
			if !ip.IsPrivate() {
				continue
			}
			if c[id] == nil {
				c[id] = make(map[string]struct{})
			}
			c[id][net.JoinHostPort(ip.String(), strconv.Itoa(e.Port))] = struct{}{}
		}
	}
}

func (c candidates) sorted() []Candidate {
	out := make([]Candidate, 0, len(c))
	for id, endpoints := range c {
		item := Candidate{Fingerprint: id}
		for a := range endpoints {
			item.Addresses = append(item.Addresses, a)
		}
		slices.Sort(item.Addresses)
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b Candidate) int { return strings.Compare(a.Fingerprint, b.Fingerprint) })
	return out
}

// Browse returns the collected results at the caller's deadline. An explicit
// cancellation interrupts discovery. No connections to candidates are made.
func Browse(ctx context.Context) ([]Candidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	nics, ips, err := interfaces(nil)
	if err != nil {
		return nil, err
	}
	// Keep the two families independent. A dual-stack zeroconf resolver can
	// fail its entire initialization when only one IP family is available.
	families := map[zeroconf.IPType]bool{}
	for _, ip := range ips {
		if net.ParseIP(ip).To4() != nil {
			families[zeroconf.IPv4] = true
		} else {
			families[zeroconf.IPv6] = true
		}
	}
	entries := make(chan *zeroconf.ServiceEntry)
	var wg sync.WaitGroup
	var failures []error
	for family := range families {
		r, err := zeroconf.NewResolver(zeroconf.SelectIfaces(nics), zeroconf.SelectIPTraffic(family))
		if err != nil {
			failures = append(failures, err)
			continue
		}
		stream := make(chan *zeroconf.ServiceEntry)
		if err := r.Browse(ctx, service, "local", stream); err != nil {
			failures = append(failures, err)
			continue
		}
		// zeroconf owns stream and closes it on cancellation. Drain even after
		// the deadline because its sender does not select on ctx.Done().
		wg.Go(func() {
			for e := range stream {
				entries <- e
			}
		})
	}
	if len(failures) == len(families) {
		return nil, errors.Join(failures...)
	}
	go func() { wg.Wait(); close(entries) }()
	found := candidates{}
	for e := range entries {
		found.add(e)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, ctx.Err()
	}
	return found.sorted(), nil
}
