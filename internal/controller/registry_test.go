package controller

import (
	"testing"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	p "remoteagent/internal/protocol"
)

func TestRejectReassignedAlias(t *testing.T) {
	m := &Manager{devices: map[string]*device{"box": {cfg: config.Device{Name: "box", Pin: "new"}}}}
	for _, action := range []string{"remote", "route-status", "route-set", "route-lock", "route-remove"} {
		q := control.Command{Action: action, Device: "box", Pin: "old", Call: p.Request{Op: "start"}}
		res := m.Handle(t.Context(), q)
		if res.Error == nil || res.Error.Code != p.Conflict {
			t.Fatalf("%s: expected fingerprint conflict, got %+v", action, res)
		}
	}
	for _, pin := range []string{"", "new"} {
		res := m.Handle(t.Context(), control.Command{Action: "show", Device: "box", Pin: pin})
		if res.Error != nil {
			t.Fatal(res.Error)
		}
	}
}
