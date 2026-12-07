package viewer

import (
	"bytes"
	"image"
	"image/color"
	"sync"
	"testing"
	"time"

	"github.com/wimpysworld/nyala/internal/render"
)

type iterm2TimestampWriter struct {
	mu      sync.Mutex
	starts  []time.Time
	ends    []time.Time
	writeCh chan int
}

func (w *iterm2TimestampWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("\x1b]1337;File=")) {
		start := time.Now()
		end := time.Now()
		w.mu.Lock()
		w.starts = append(w.starts, start)
		w.ends = append(w.ends, end)
		count := len(w.starts)
		w.mu.Unlock()
		select {
		case w.writeCh <- count:
		default:
		}
	}
	return len(p), nil
}

// TestITerm2PostWritePacingGate catches unpaced back-to-back iTerm2 OSC 1337
// frame writes that trigger iTerm2's releaseOverwrittenImagesIn Metal race
// (brown placeholder flashes). It exercises streamSession.loop with real JPEG
// frames and asserts that a burst arriving right after frame 1 waits out
// iterm2MinSettle after frame 1's write completes before emitting frame 2.
func TestITerm2PostWritePacingGate(t *testing.T) {
	st := NewState(40, 12)
	st.Backend = BackendITerm2
	st.SetEnabled([]Backend{BackendITerm2, BackendBlock})

	frames := make(chan render.Frame, 4)
	eng := &fakeEngine{frames: frames}
	tw := &iterm2TimestampWriter{writeCh: make(chan int, 4)}
	sess := &streamSession{
		eng: eng,
		st:  &st,
		tty: tw,
	}

	keys := make(chan keyEvent)
	loopDone := make(chan error, 1)
	go func() {
		loopDone <- sess.loop(nil, keys)
	}()

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.SetRGBA(0, 0, color.RGBA{R: 12, G: 120, B: 200, A: 255})
	jpegPayload := encodedJPEG(t, img)

	// Frame 1 must emit immediately without waiting on the settle gate.
	frames <- render.Frame{EncodedPNG: jpegPayload}
	select {
	case got := <-tw.writeCh:
		if got != 1 {
			t.Fatalf("first write count = %d, want 1", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first iTerm2 frame write")
	}

	// Send two rapid frames immediately after frame 1; the gate must hold them
	// back until iterm2MinSettle elapses after frame 1's write completed
	// and coalesce them into one follow-up emit.
	frames <- render.Frame{EncodedPNG: jpegPayload}
	frames <- render.Frame{EncodedPNG: jpegPayload}
	select {
	case got := <-tw.writeCh:
		if got != 2 {
			t.Fatalf("second write count = %d, want 2", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for paced second iTerm2 frame write")
	}

	close(frames)
	if err := <-loopDone; err != nil {
		t.Fatalf("streamSession.loop returned error: %v", err)
	}

	tw.mu.Lock()
	defer tw.mu.Unlock()
	if len(tw.starts) != 2 {
		t.Fatalf("OSC 1337 frame writes = %d, want 2 (burst must coalesce while gated)", len(tw.starts))
	}
	gap := tw.starts[1].Sub(tw.ends[0])
	// Allow a small timer-jitter slack below iterm2MinSettle while still
	// failing decisively if the post-write settle gate is removed.
	minGap := iterm2MinSettle - 5*time.Millisecond
	if gap < minGap {
		t.Fatalf("gap between iTerm2 frame 1 end and frame 2 start = %s, want >= %s", gap, minGap)
	}

	// Larger writes scale the settle window linearly up to iterm2MaxSettle so
	// high-resolution frames keep iTerm2's Metal decode race closed.
	if got := iterm2SettleDelay(7 * time.Millisecond); got != iterm2MinSettle {
		t.Fatalf("iterm2SettleDelay(7ms) = %s, want %s", got, iterm2MinSettle)
	}
	if got := iterm2SettleDelay(17 * time.Millisecond); got != 68*time.Millisecond {
		t.Fatalf("iterm2SettleDelay(17ms) = %s, want 68ms", got)
	}
	if got := iterm2SettleDelay(time.Second); got != iterm2MaxSettle {
		t.Fatalf("iterm2SettleDelay(1s) = %s, want %s", got, iterm2MaxSettle)
	}

	// Switching away from BackendITerm2 must never leave another backend gated.
	st.Backend = BackendBlock
	if sess.iterm2Gated() {
		t.Fatal("BackendBlock was gated by iterm2Gated")
	}
}
