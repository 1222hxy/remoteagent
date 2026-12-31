// Package terminal runs a local program with pipes or a pseudo-terminal.
package terminal

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"sync"
	"time"
)

type Options struct {
	Args       []string // Executable followed by arguments. Start never adds a shell.
	Dir        string
	PTY        bool
	Cols, Rows int // Zero selects 80 columns or 24 rows.
}

// Process methods may be called concurrently. Always call Wait to free resources.
type Process struct {
	child  *os.Process
	input  io.WriteCloser
	resize func(cols, rows int) error
	wait   func() (int, error)
}

// Bound the time spent draining descriptors inherited by a long-lived child.
const drainTimeout = 2 * time.Second

// Start streams output to the supplied writers. PTYs merge both streams into
// stdout. A nil writer discards that stream.
func Start(o Options, stdout, stderr io.Writer) (*Process, error) {
	if len(o.Args) == 0 || o.Args[0] == "" {
		return nil, errors.New("terminal: missing executable")
	}
	cmd := exec.Command(o.Args[0], o.Args[1:]...)
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	cmd.Dir = o.Dir
	if o.PTY {
		if o.Cols == 0 {
			o.Cols = 80
		}
		if o.Rows == 0 {
			o.Rows = 24
		}
		if err := checkSize(o.Cols, o.Rows); err != nil {
			return nil, err
		}
		if stdout == nil {
			stdout = io.Discard
		}
		return startPTY(cmd, stdout, o.Cols, o.Rows)
	}

	configurePipes(cmd)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = drainTimeout
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &Process{
		child: cmd.Process,
		input: in,
		wait:  sync.OnceValues(func() (int, error) { return waitCommand(cmd) }),
	}, nil
}

func checkSize(cols, rows int) error {
	if cols < 1 || rows < 1 || cols > math.MaxInt16 || rows > math.MaxInt16 {
		return fmt.Errorf("terminal: invalid size %dx%d", cols, rows)
	}
	return nil
}

func (p *Process) Write(data []byte) (int, error) { return p.input.Write(data) }

// CloseInput sends EOF on a pipe. A terminal has no independent input half.
func (p *Process) CloseInput() error {
	if p.resize != nil {
		return fmt.Errorf("terminal: close PTY input: %w", errors.ErrUnsupported)
	}
	return p.input.Close()
}

// Interrupt sends the Ctrl+C key on a PTY, or a process signal on a pipe.
// The program may handle or ignore the interrupt.
func (p *Process) Interrupt() error {
	if p.resize == nil {
		return interruptPipe(p.child)
	}
	_, err := p.Write([]byte{3})
	return err
}

func (p *Process) Resize(cols, rows int) error {
	if p.resize == nil {
		return fmt.Errorf("terminal: resize pipe: %w", errors.ErrUnsupported)
	}
	if err := checkSize(cols, rows); err != nil {
		return err
	}
	return p.resize(cols, rows)
}

func (p *Process) Kill() error { return killProcess(p.child) }

// Wait returns a normal exit code (including nonzero), or -1 when no exit
// status is available. It waits for output delivery before returning.
func (p *Process) Wait() (exitCode int, err error) { return p.wait() }

func waitCommand(cmd *exec.Cmd) (int, error) {
	err := cmd.Wait()
	code := cmd.ProcessState.ExitCode()
	if _, exited := err.(*exec.ExitError); exited && code >= 0 {
		err = nil
	}
	return code, err
}

// A PTY must be read concurrently, even while the OS closes the console.
// Continue draining after an output error so a failed writer cannot deadlock it.
func pumpOutput(out *os.File, dst io.Writer) func() error {
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(dst, out)
		if err != nil {
			_, _ = io.Copy(io.Discard, out)
		}
		done <- err
	}()
	return func() error {
		defer out.Close()
		select {
		case err := <-done:
			return err
		case <-time.After(drainTimeout):
			out.Close()
			<-done
			return exec.ErrWaitDelay
		}
	}
}
