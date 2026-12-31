package discovery

import (
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/grandcat/zeroconf"
)

func TestCandidates(t *testing.T) {
	// All entries are fixtures. Neither side opens a socket.
	found := candidates{}
	id := strings.Repeat("a", 64)
	e := zeroconf.NewServiceEntry(instance(id, 7100), service, "local")
	e.HostName = e.Instance + ".local."
	e.TTL = 120
	e.Port = 7100
	e.AddrIPv4 = []net.IP{net.ParseIP("10.1.2.4"), net.ParseIP("127.0.0.1")}
	e.Text = []string{"v=1", "fp=" + id, "fp=" + id}
	found.add(e)
	if len(found) != 0 {
		t.Fatal("conflicting metadata accepted")
	}
	e.Text = e.Text[:2]
	found.add(e)
	e.AddrIPv4 = append(e.AddrIPv4, net.ParseIP("10.1.2.3"))
	found.add(e)
	got := found.sorted()
	if len(got) != 1 || got[0].Fingerprint != id || !slices.Equal(got[0].Addresses, []string{"10.1.2.3:7100", "10.1.2.4:7100"}) {
		t.Fatalf("unexpected candidates: %+v", got)
	}
}
