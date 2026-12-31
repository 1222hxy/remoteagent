// Package localipc provides a local byte stream for a single user's controller.
package localipc

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
)

// SecureDir creates a private application directory or verifies the existing
// one. It never changes permissions on an existing directory. Use an absolute
// path below a trusted parent, and pass the same path to Listen and Dial.
func SecureDir(dir string) error {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
		return fmt.Errorf("expected an absolute application subdirectory: %q", dir)
	}
	return secureDir(dir)
}

// Listen reserves dir's endpoint until the listener is closed.
func Listen(dir string) (net.Listener, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("expected an absolute directory: %q", dir)
	}
	return listen(filepath.Clean(dir))
}

// Dial connects to the listener for dir. Give ctx a deadline to bound the wait
// for a busy Windows pipe. The context does not affect an established stream.
func Dial(ctx context.Context, dir string) (net.Conn, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("expected an absolute directory: %q", dir)
	}
	return dial(ctx, filepath.Clean(dir))
}
