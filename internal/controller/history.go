package controller

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"remoteagent/internal/config"
	p "remoteagent/internal/protocol"
	"remoteagent/internal/store"
)

// Store identifiers only. Commands, keystrokes and captured output never enter this file.
type entry struct {
	Device    string    `json:"device"`
	Pin       string    `json:"fingerprint"`
	RequestID string    `json:"request_id"`
	Op        string    `json:"op"`
	ID        string    `json:"id,omitempty"`
	State     string    `json:"state"`
	Timestamp time.Time `json:"timestamp"`
}
type journal struct {
	mu      sync.Mutex
	file    string
	Recent  []entry          `json:"recent"`
	Cursors map[string]int64 `json:"cursors"`
}

func (h *journal) open(dir string) error {
	h.file = filepath.Join(dir, "history.json")
	e := store.Load(h.file, h)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if h.Cursors == nil {
		h.Cursors = make(map[string]int64)
	}
	return nil
}
func (h *journal) list(device string) []entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := []entry{}
	for i := len(h.Recent) - 1; i >= 0; i-- {
		v := h.Recent[i]
		if device == "" || device == v.Device {
			result = append(result, v)
		}
	}
	return result
}
func (h *journal) cursor(d config.Device, id string) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.Cursors[d.Pin+":"+id]
}

func (h *journal) begin(d config.Device, q p.Request) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Recent = append(h.Recent, entry{Device: d.Name, Pin: d.Pin, RequestID: q.RequestID, Op: q.Op, ID: q.ID, State: "pending", Timestamp: time.Now().UTC()})
	if len(h.Recent) > 256 {
		h.Recent = slices.Delete(h.Recent, 0, len(h.Recent)-256)
	}
	return store.Save(h.file, h)
}
func (h *journal) record(d config.Device, q p.Request, r p.Response) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	dirty := false
	if q.Op == "read" && r.Status != nil {
		key := d.Pin + ":" + q.ID
		if r.NextOffset > h.Cursors[key] {
			if len(h.Cursors) >= 1024 {
				for old := range h.Cursors {
					if old != key {
						delete(h.Cursors, old)
						break
					}
				}
			}
			h.Cursors[key] = r.NextOffset
			dirty = true
		}
	}
	if q.Mutating() || q.Op == "lookup" || r.Status != nil && r.Done() {
		for i := len(h.Recent) - 1; i >= 0; i-- {
			v := &h.Recent[i]
			if v.Pin != d.Pin {
				continue
			}
			if q.RequestID != "" && v.RequestID == q.RequestID {
				switch {
				case r.Error != nil:
					v.State = string(r.Error.Code)
				case r.Status != nil:
					v.State = r.State
					v.ID = r.ID()
				default:
					v.State = "ok"
				}
				dirty = true
				break
			}
			if r.Status != nil && r.Done() && v.ID == r.ID() && v.State == "running" && (v.Op == "start" || v.Op == "open") {
				v.State = r.State
				dirty = true
			}
		}
	}
	if dirty {
		return store.Save(h.file, h)
	}
	return nil
}
