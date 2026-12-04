//go:build !windows

package viewer

import (
	"fmt"
	"os"

	cterm "github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

// OpenTTY returns the terminal file that Nyala uses for capability probes,
// sizing, input reads, rendering, and terminal restoration. When stdin is
// already a read-write terminal it returns stdin with a no-op closer;
// otherwise it opens /dev/tty read-write and verifies that it is a terminal.
func OpenTTY(stdin *os.File) (*os.File, func() error, error) {
	if stdin != nil && cterm.IsTerminal(stdin.Fd()) {
		if flags, err := unix.FcntlInt(stdin.Fd(), unix.F_GETFL, 0); err == nil && flags&unix.O_ACCMODE == unix.O_RDWR {
			return stdin, func() error { return nil }, nil
		}
	}

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("viewer: no controlling terminal available: %w", err)
	}
	if !cterm.IsTerminal(tty.Fd()) {
		_ = tty.Close()
		return nil, nil, fmt.Errorf("viewer: /dev/tty is not a terminal")
	}
	return tty, tty.Close, nil
}
