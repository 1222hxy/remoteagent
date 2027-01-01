package tui

import (
	"os"

	"golang.org/x/sys/windows"
)

// Keep Ctrl+C as a key between pages too. Classic console selection can
// suspend output indefinitely, so disable Quick Edit only for this session.
func consoleSession() func() {
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return func() {}
	}
	next := (mode | windows.ENABLE_EXTENDED_FLAGS) &^ (windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_QUICK_EDIT_MODE)
	if windows.SetConsoleMode(h, next) != nil {
		return func() {}
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }
}

// Bubble Tea reads native Windows input records even without a renderer.
func plainKeys() (func(), error) { return func() {}, nil }

// Bubble Tea needs both modes. Probe before switching to raw input, since
// older Windows consoles can support VT output but reject VT input.
func supportsVT() bool {
	// Prefer native, line-oriented input on pre-1809 Windows consoles.
	if v := windows.RtlGetVersion(); v.MajorVersion < 10 || (v.MajorVersion == 10 && v.BuildNumber < 17763) {
		return false
	}
	supported := func(file *os.File, flag uint32) bool {
		h := windows.Handle(file.Fd())
		var mode uint32
		if windows.GetConsoleMode(h, &mode) != nil {
			return false
		}
		if mode&flag != 0 {
			return true
		}
		if windows.SetConsoleMode(h, mode|flag) != nil {
			return false
		}
		return windows.SetConsoleMode(h, mode) == nil
	}
	return supported(os.Stdin, windows.ENABLE_VIRTUAL_TERMINAL_INPUT) && supported(os.Stdout, windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
}
