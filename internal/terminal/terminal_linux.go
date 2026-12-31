package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func DefaultShell() []string { return []string{"/bin/sh"} }

func cancelWrite(f *os.File, _ <-chan struct{}) { _ = f.SetWriteDeadline(time.Now()) }

func configurePipes(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func interruptPipe(child *os.Process) error { return signalGroup(child, unix.SIGINT) }
func killProcess(child *os.Process) error   { return signalGroup(child, unix.SIGKILL) }

// Both modes give the child its own process group. On older kernels, signal
// the child alone instead of risking a recycled numeric group ID.
func signalGroup(child *os.Process, sig unix.Signal) error {
	var sendErr error
	err := child.WithHandle(func(handle uintptr) {
		sendErr = unix.PidfdSendSignal(int(handle), sig, nil, unix.PIDFD_SIGNAL_PROCESS_GROUP)
	})
	if errors.Is(err, os.ErrNoHandle) || errors.Is(sendErr, unix.EINVAL) {
		return child.Signal(sig)
	}
	if err != nil {
		return err
	}
	return sendErr
}

func startPTY(cmd *exec.Cmd, stdout io.Writer, cols, rows int) (*Process, error) {
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	// creack/pty calls Fd during setup, which switches back to blocking I/O.
	// Restore polling so Close unblocks an outstanding Read or Write.
	if err := unix.SetNonblock(int(master.Fd()), true); err != nil {
		master.Close()
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	drain := pumpOutput(master, stdout)
	return &Process{
		child: cmd.Process,
		input: master,
		resize: func(cols, rows int) error {
			raw, err := master.SyscallConn()
			if err != nil {
				return err
			}
			size := &unix.Winsize{Col: uint16(cols), Row: uint16(rows)}
			var resizeErr error
			if err := raw.Control(func(fd uintptr) {
				resizeErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, size)
			}); err != nil {
				return err
			}
			return resizeErr
		},
		wait: sync.OnceValues(func() (int, error) {
			code, err := waitCommand(cmd)
			// The Linux master returns EIO once the last slave closes.
			outErr := drain()
			var readErr *os.PathError
			if errors.As(outErr, &readErr) && readErr.Op == "read" && errors.Is(outErr, unix.EIO) {
				outErr = nil
			}
			return code, errors.Join(err, outErr)
		}),
	}, nil
}
