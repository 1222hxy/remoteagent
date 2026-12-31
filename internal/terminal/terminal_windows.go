package terminal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func DefaultShell() []string { return []string{"cmd.exe", "/D", "/Q"} }

// Anonymous Windows pipes use synchronous I/O and do not support write
// deadlines. Cancel only this writer, retaining the handle for later input.
func cancelWrite(f *os.File, done <-chan struct{}) {
	raw, err := f.SyscallConn()
	if err != nil {
		return
	}
	for {
		err := raw.Control(func(fd uintptr) { _ = windows.CancelIoEx(windows.Handle(fd), nil) })
		if err != nil {
			return
		}
		// Cancellation can race the OS submission of the write.
		select {
		case <-done:
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func configurePipes(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// Ctrl+Break can be targeted at a process group sharing our console. Never
// broadcast Ctrl+C to the host console or terminate a task as a fallback.
func interruptPipe(child *os.Process) error {
	var signalErr error
	if err := child.WithHandle(func(uintptr) {
		signalErr = windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(child.Pid))
	}); err != nil {
		return err
	}
	return signalErr
}

func killProcess(child *os.Process) error { return child.Kill() }

func coord(cols, rows int) windows.Coord {
	return windows.Coord{X: int16(cols), Y: int16(rows)}
}

func startPTY(cmd *exec.Cmd, stdout io.Writer, cols, rows int) (*Process, error) {
	if err := windows.NewLazySystemDLL("kernel32.dll").NewProc("CreatePseudoConsole").Find(); err != nil {
		return nil, fmt.Errorf("terminal: ConPTY unavailable: %w", errors.ErrUnsupported)
	}
	input, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer input.Close()
	reader, output, err := os.Pipe()
	if err != nil {
		writer.Close()
		return nil, err
	}
	defer output.Close()
	var console windows.Handle
	if err := windows.CreatePseudoConsole(coord(cols, rows), windows.Handle(input.Fd()), windows.Handle(output.Fd()), 0, &console); err != nil {
		reader.Close()
		writer.Close()
		return nil, fmt.Errorf("terminal: create ConPTY: %w", err)
	}
	child, err := launchConsole(cmd, console)
	if err != nil {
		reader.Close()
		writer.Close()
		windows.ClosePseudoConsole(console)
		return nil, err
	}

	drain := pumpOutput(reader, stdout)
	var mu sync.Mutex // Prevent a resize from racing console destruction.
	return &Process{
		child: child,
		input: writer,
		resize: func(cols, rows int) error {
			mu.Lock()
			defer mu.Unlock()
			if console == 0 {
				return os.ErrProcessDone
			}
			return windows.ResizePseudoConsole(console, coord(cols, rows))
		},
		wait: sync.OnceValues(func() (int, error) {
			state, err := child.Wait()
			mu.Lock()
			handle := console
			console = 0
			mu.Unlock()
			writer.Close()
			// ClosePseudoConsole may wait for the final frame to be read.
			// Break its pipe if delivery stalls during shutdown.
			stop := time.AfterFunc(drainTimeout, func() { reader.Close() })
			windows.ClosePseudoConsole(handle)
			stop.Stop()
			return state.ExitCode(), errors.Join(err, drain())
		}),
	}, nil
}

func launchConsole(cmd *exec.Cmd, console windows.Handle) (*os.Process, error) {
	path := cmd.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(cmd.Dir, path)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	path, err = exec.LookPath(path)
	if err != nil {
		return nil, err
	}
	app, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	args, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(cmd.Args))
	if err != nil {
		return nil, err
	}
	var dir *uint16
	if cmd.Dir != "" {
		dir, err = windows.UTF16PtrFromString(cmd.Dir)
		if err != nil {
			return nil, err
		}
	}

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE takes the opaque HPCON value itself.
	hpc := *(*unsafe.Pointer)(unsafe.Pointer(&console))
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, hpc, unsafe.Sizeof(console)); err != nil {
		return nil, err
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	// Zero standard handles let ConPTY create its own even when the host's
	// stdin, stdout, and stderr are redirected to pipes.
	si.Flags = windows.STARTF_USESTDHANDLES
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(app, args, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT, nil, dir, &si.StartupInfo, &pi); err != nil {
		return nil, fmt.Errorf("terminal: start ConPTY process: %w", err)
	}
	defer windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	child, err := os.FindProcess(int(pi.ProcessId))
	if err != nil {
		windows.TerminateProcess(pi.Process, 1)
		return nil, err
	}
	return child, nil
}
