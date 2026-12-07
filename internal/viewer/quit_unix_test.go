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

// TestLoopExitsCleanlyOnQuitSignal verifies that SIGUSR1 delivered through
// notifyQuit exits streamSession.loop with a nil error.
func TestLoopExitsCleanlyOnQuitSignal(t *testing.T) {
	eng := &fakeEngine{frames: make(chan render.Frame)}
	st := NewState(80, 24)
	quit, stop := notifyQuit()
	defer stop()
	var out bytes.Buffer
	s := &streamSession{
		eng:     eng,
		st:      &st,
		tty:     &out,
		quitSig: quit,
	}

	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR1); err != nil {
		t.Fatalf("send SIGUSR1: %v", err)
	}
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
