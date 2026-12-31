package terminal

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"testing"
	"time"
)

// Use this test executable as the child to avoid depending on shell syntax,
// startup files, or external tools.
func TestMain(m *testing.M) {
	if len(os.Args) != 3 || os.Args[1] != "--terminal-child" {
		os.Exit(m.Run())
	}
	switch os.Args[2] {
	case "interactive":
		interrupt := make(chan os.Signal, 1)
		signal.Notify(interrupt, os.Interrupt)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		fmt.Fprintln(os.Stderr, "received-"+strings.TrimSpace(line))
		<-interrupt
		fmt.Println("interrupted")
		os.Exit(0)
	default:
		data, _ := io.ReadAll(os.Stdin)
		wd, _ := os.Getwd()
		fmt.Fprintf(os.Stdout, "%s|%s|%s", wd, os.Args[2], data)
		fmt.Fprint(os.Stderr, "diagnostic")
		os.Exit(17)
	}
}

func startTest(t *testing.T, o Options, stdout, stderr io.Writer) *Process {
	t.Helper()
	p, err := Start(o, stdout, stderr)
	if err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(10*time.Second, func() { p.Kill() })
	t.Cleanup(func() {
		timer.Stop()
		p.Kill()
		p.Wait()
	})
	return p
}

func TestPipes(t *testing.T) {
	var out, diag bytes.Buffer
	dir := t.TempDir()
	const arg = "a b & *"
	p := startTest(t, Options{Args: []string{os.Args[0], "--terminal-child", arg}, Dir: dir}, &out, &diag)
	if _, err := io.WriteString(p, "data"); err != nil {
		t.Fatal(err)
	}
	if err := p.CloseInput(); err != nil {
		t.Fatal(err)
	}
	if code, err := p.Wait(); err != nil || code != 17 {
		t.Fatalf("Wait = %d, %v", code, err)
	}
	if out.String() != dir+"|"+arg+"|data" || diag.String() != "diagnostic" {
		t.Fatalf("stdout %q, stderr %q", out.String(), diag.String())
	}
}

type capture struct {
	buf   bytes.Buffer
	ready chan struct{}
}

func (c *capture) Write(b []byte) (int, error) {
	n, err := c.buf.Write(b)
	if bytes.Contains(c.buf.Bytes(), []byte("received-hello")) {
		select {
		case c.ready <- struct{}{}:
		default:
		}
	}
	return n, err
}

func TestInteractivePTY(t *testing.T) {
	out := &capture{ready: make(chan struct{}, 1)}
	var diag bytes.Buffer
	p := startTest(t, Options{Args: []string{os.Args[0], "--terminal-child", "interactive"}, PTY: true}, out, &diag)
	if err := p.Resize(100, 32); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(p.CloseInput(), errors.ErrUnsupported) {
		t.Fatal("PTY should reject half-close")
	}
	if _, err := io.WriteString(p, "hello\r"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-out.ready:
	case <-time.After(5 * time.Second):
		p.Kill()
		p.Wait()
		t.Fatalf("no response to input, got %q", out.buf.String())
	}
	if err := p.Interrupt(); err != nil {
		t.Fatal(err)
	}
	if code, err := p.Wait(); err != nil || code != 0 || !strings.Contains(out.buf.String(), "interrupted") || diag.Len() != 0 {
		t.Fatalf("Wait = %d, %v; stdout %q, stderr %q", code, err, out.buf.String(), diag.String())
	}
}

func TestKill(t *testing.T) {
	for _, pty := range []bool{false, true} {
		p := startTest(t, Options{Args: []string{os.Args[0], "--terminal-child", "blocked"}, PTY: pty}, nil, nil)
		done := make(chan struct{})
		go func() {
			p.Wait()
			close(done)
		}()
		if err := p.Kill(); err != nil {
			t.Fatal(err)
		}
		<-done
		// Linux reports a signal. Windows provides a termination code.
		if code, err := p.Wait(); !(code == -1 && err != nil || code == 1 && err == nil) {
			t.Fatalf("PTY %t: unexpected kill result %d, %v", pty, code, err)
		}
		if _, err := io.WriteString(p, "x"); err == nil {
			t.Fatal("input remained open after Wait")
		}
	}
}
