package localipc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func secureDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := openPrivateDir(dir)
	if err != nil {
		return err
	}
	return f.Close()
}

func openPrivateDir(dir string) (*os.File, error) {
	f, err := os.OpenFile(dir, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, fmt.Errorf("directory must belong to the current user and have mode 0700: %q", dir)
	}
	return f, nil
}

// Anchor all operations to the verified directory, and keep even deeply
// nested configuration paths within Linux's sockaddr_un length limit.
func socketPath(dir *os.File) string {
	return fmt.Sprintf("/proc/self/fd/%d/control.sock", dir.Fd())
}

type socketListener struct {
	net.Listener
	dir    *os.File
	socket os.FileInfo
	once   sync.Once
}

func (l *socketListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if sameUser(conn) {
			return conn, nil
		}
		conn.Close()
	}
}

// Check the credentials supplied by the kernel before exchanging data.
func sameUser(conn net.Conn) bool {
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return false
	}
	var matches bool
	err = raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		matches = err == nil && cred.Uid == uint32(os.Geteuid())
	})
	return err == nil && matches
}

func (l *socketListener) Close() error {
	err := net.ErrClosed
	l.once.Do(func() {
		err = l.Listener.Close()
		path := socketPath(l.dir)
		if current, statErr := os.Lstat(path); statErr == nil && current.Mode()&os.ModeSocket != 0 && os.SameFile(current, l.socket) {
			err = errors.Join(err, os.Remove(path))
		}
		err = errors.Join(err, l.dir.Close())
	})
	return err
}

func listen(dir string) (net.Listener, error) {
	f, err := openPrivateDir(dir)
	if err != nil {
		return nil, err
	}
	// Lock the directory inode so there is no separate lock file to replace
	// or clean up. The kernel releases the lock if the process crashes.
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, &os.PathError{Op: "lock", Path: dir, Err: err}
	}
	path := socketPath(f)
	if err = removeStaleSocket(path); err != nil {
		f.Close()
		return nil, err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		f.Close()
		return nil, err
	}
	l.SetUnlinkOnClose(false)
	info, err := os.Lstat(path)
	if err != nil {
		l.Close()
		f.Close()
		return nil, err
	}
	return &socketListener{Listener: l, dir: f, socket: info}, nil
}

func removeStaleSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("refusing to remove unexpected entry: %q", path)
	}
	// Another application may own a live socket without using our lock.
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err == nil {
		conn.Close()
		return fmt.Errorf("socket already in use: %q", path)
	}
	if !errors.Is(err, unix.ECONNREFUSED) {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if current.Mode()&os.ModeSocket == 0 || !os.SameFile(info, current) {
		return fmt.Errorf("socket changed during stale check: %q", path)
	}
	return os.Remove(path)
}

func dial(ctx context.Context, dir string) (net.Conn, error) {
	f, err := openPrivateDir(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socketPath(f))
	if err != nil {
		return nil, err
	}
	if !sameUser(conn) {
		conn.Close()
		return nil, errors.New("could not verify socket peer as the current user")
	}
	return conn, nil
}
