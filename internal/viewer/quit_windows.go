//go:build windows

package viewer

import (
	"errors"
	"os"
)

var errGracefulQuit = errors.New("viewer: graceful quit")

// notifyQuit returns a nil channel on Windows, where SIGUSR1 does not exist.
func notifyQuit() (<-chan os.Signal, func()) {
	return nil, func() {}
}
