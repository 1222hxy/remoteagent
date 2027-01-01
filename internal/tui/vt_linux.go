package tui

import (
	"golang.org/x/term"
	"os"
)

func consoleSession() func() { return func() {} }
func plainKeys() (func(), error) {
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, err
	}
	return func() { _ = term.Restore(fd, state) }, nil
}

func supportsVT() bool { return true }
