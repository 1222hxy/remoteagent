package tui

import (
	"os"

	"golang.org/x/sys/windows"
)

// Bubble Tea needs both modes. Probe before switching to raw input, since
// older Windows consoles can support VT output but reject VT input.
func supportsVT() bool {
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
