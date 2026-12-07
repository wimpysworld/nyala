//go:build !windows

package viewer

import (
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// errGracefulQuit signals that waitForNavigate exited on SIGUSR1 before the
// live loop started, so Stream returns nil without entering loop.
var errGracefulQuit = errors.New("viewer: graceful quit")

// notifyQuit returns a channel that receives on SIGUSR1 to request a clean
// session exit (identical to pressing Ctrl+Q), and a stop function that ends
// the notification.
func notifyQuit() (<-chan os.Signal, func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGUSR1)
	return ch, func() { signal.Stop(ch) }
}
