//go:build windows

package viewer

import (
	"errors"
	"os"

	cterm "github.com/charmbracelet/x/term"
)

// OpenTTY returns the terminal file that Nyala uses for capability probes,
// sizing, input reads, rendering, and terminal restoration. On Windows it uses
// stdin when stdin is attached to a console and returns an error otherwise.
func OpenTTY(stdin *os.File) (*os.File, func() error, error) {
	if stdin != nil && cterm.IsTerminal(stdin.Fd()) {
		return stdin, func() error { return nil }, nil
	}
	return nil, nil, errors.New("viewer: no controlling terminal available")
}
