package session

import (
	"bytes"

	p "remoteagent/internal/protocol"
)

// history is guarded by job.mu. One cursor covers both streams in the order
// their bytes were received. Each byte has a stream label so even alternating
// single-byte writes use bounded memory. Labels are implicit for a PTY.
type history struct {
	capacity  int
	buf, tags []byte
	end       int64
	pty       bool
}

func (h *history) append(data []byte, stream byte) {
	if len(data) == 0 {
		return
	}
	next := h.end + int64(len(data))
	if len(data) > h.capacity {
		data = data[len(data)-h.capacity:]
	}
	at := next - int64(len(data))
	if len(h.buf) < h.capacity {
		if next > int64(len(h.buf)) {
			size := min(int(next), h.capacity)
			h.buf = append(h.buf, make([]byte, size-len(h.buf))...)
			if !h.pty {
				h.tags = append(h.tags, make([]byte, size-len(h.tags))...)
			}
		}
	}
	pos := int(at % int64(h.capacity))
	for len(data) > 0 {
		n := copy(h.buf[pos:], data)
		if !h.pty {
			for i := pos; i < pos+n; i++ {
				h.tags[i] = stream
			}
		}
		data = data[n:]
		pos = 0
	}
	h.end = next
}
func (h *history) first() int64 { return h.end - int64(len(h.buf)) }
func (h *history) read(s *p.Status, off int64) {
	if off < h.first() {
		off = h.first()
		s.Gap = true
	}
	limit := min(h.end, off+p.ReadSize)
	for off < limit && len(s.Chunks) < 512 {
		i := int(off % int64(h.capacity))
		j := min(len(h.buf), i+int(limit-off))
		name := "terminal"
		if !h.pty {
			tag := h.tags[i]
			if tag == 'e' {
				name = "stderr"
			} else {
				name = "stdout"
			}
			for k := i + 1; k < j; k++ {
				if h.tags[k] != tag {
					j = k
					break
				}
			}
		}
		s.Chunks = append(s.Chunks, p.Chunk{Stream: name, Data: bytes.Clone(h.buf[i:j])})
		off += int64(j - i)
	}
	s.NextOffset = off
}
