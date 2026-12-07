//go:build !windows

package viewer

import (
	"bytes"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/wimpysworld/nyala/internal/render"
)

// TestLoopExitsCleanlyOnQuitSignal catches a broken SIGUSR1 clean-quit path
// that would prevent host benchmark runs from flushing their fps summary.
func TestLoopExitsCleanlyOnQuitSignal(t *testing.T) {
	eng := &fakeEngine{frames: make(chan render.Frame)}
	st := NewState(80, 24)
	quit := make(chan os.Signal, 1)
	var out bytes.Buffer
	s := &streamSession{
		eng:     eng,
		st:      &st,
		tty:     &out,
		quitSig: quit,
	}

	quit <- syscall.SIGUSR1
	done := make(chan error, 1)
	go func() {
		done <- s.loop(nil, make(chan keyEvent))
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("loop returned error on quit signal: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("loop did not exit on quit signal")
	}
}
