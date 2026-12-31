package session

import (
	p "remoteagent/internal/protocol"
	"testing"
)

func TestResumeAfterWrap(t *testing.T) {
	h := history{capacity: 6}
	h.append([]byte("abcdefg"), 'o')
	h.append([]byte("hi"), 'e')
	s := p.Status{}
	h.read(&s, 1)
	var out, diag string
	for _, c := range s.Chunks {
		if c.Stream == "stdout" {
			out += string(c.Data)
		} else if c.Stream == "stderr" {
			diag += string(c.Data)
		}
	}
	if !s.Gap || s.NextOffset != 9 || out != "defg" || diag != "hi" {
		t.Fatalf("unexpected replay: %+v", s)
	}
	h.append([]byte("j"), 'o')
	replay := p.Status{}
	h.read(&replay, s.NextOffset)
	if replay.Gap || len(replay.Chunks) != 1 || string(replay.Chunks[0].Data) != "j" {
		t.Fatal("cursor repeated or lost output")
	}
}
