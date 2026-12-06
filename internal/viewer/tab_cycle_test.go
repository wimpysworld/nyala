package viewer

import (
	"bytes"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wimpysworld/nyala/internal/render"
	"github.com/wimpysworld/nyala/internal/render/block"
)

// tabCycleEngine drives the streamSession end to end for the backend-cycle
// test. It records each requested backend and pushes one
// fresh frame so the drawing loop repaints with the newly selected backend,
// mimicking the real engine's restartStream re-emit.
type tabCycleEngine struct {
	fakeEngine
	kittyPNG string

	mu    sync.Mutex
	names []string
}

func (e *tabCycleEngine) ConfigureCapture(backend Backend, _, _, _, _ int, _ bool) error {
	e.mu.Lock()
	e.names = append(e.names, backend.String())
	e.mu.Unlock()
	// The real engine restarts the screencast with the selected backend's frame
	// representation. Mirror that so the loop repaints through the production seam.
	if backend == BackendKitty {
		e.frames <- render.Frame{EncodedPNG: e.kittyPNG}
		return nil
	}
	e.frames <- render.Frame{Img: image.NewRGBA(image.Rect(0, 0, 16, 16))}
	return nil
}

func (e *tabCycleEngine) backends() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.names...)
}

// syncBuf is a concurrency-safe sink for the pipe reader goroutine.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitFor polls fn until it returns true or the deadline passes.
func waitFor(d time.Duration, fn func() bool) bool {
	deadline := time.After(d)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if fn() {
			return true
		}
		select {
		case <-deadline:
			return fn()
		case <-tick.C:
		}
	}
}

func TestBackendCycleUsesActiveFrameRepresentation(t *testing.T) {
	st := NewState(8, 4)
	st.SetEnabled([]Backend{BackendKitty, BackendBlock})
	st.SetDiff(&block.GridDiff{})
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	pngData := encodedPNG(t, img)

	st.CycleBackend()
	if st.Backend != BackendBlock {
		t.Fatalf("backend after first cycle = %d, want Block", st.Backend)
	}
	var blockOut bytes.Buffer
	if err := st.RenderStreamFrame(render.Frame{EncodedPNG: pngData}, &blockOut); err != nil {
		t.Fatalf("render queued Kitty PNG through Block: %v", err)
	}
	if blockOut.Len() == 0 {
		t.Fatal("queued Kitty PNG produced no Block output")
	}

	st.CycleBackend()
	if st.Backend != BackendKitty {
		t.Fatalf("backend after second cycle = %d, want Kitty", st.Backend)
	}
	var stale bytes.Buffer
	if err := st.RenderStreamFrame(render.Frame{Img: img}, &stale); err != nil {
		t.Fatalf("render stale pixel frame through Kitty: %v", err)
	}
	if stale.Len() != 0 {
		t.Fatalf("stale pixel frame wrote %d bytes through Kitty, want 0", stale.Len())
	}
	var kittyOut bytes.Buffer
	if err := st.RenderStreamFrame(render.Frame{EncodedPNG: pngData}, &kittyOut); err != nil {
		t.Fatalf("render restarted direct PNG through Kitty: %v", err)
	}
	if !strings.Contains(kittyOut.String(), "f=100") || !strings.Contains(kittyOut.String(), "i=1") {
		t.Fatalf("restarted Kitty output lacks direct PNG under id 1: %q", kittyOut.String())
	}
}

// TestFPSBlockToKittyClearsBeforeFrameAndResetsDiff pins the byte order and
// diff reset on a Block-to-Kitty cycle with the FPS overlay armed. The Block
// differ leaves the last cell's SGR background active, and terminals erase with
// the current background (background colour erase), so an unreset ESC[2J fills
// every cell with a non-default background that occludes kittyFPSPageZ frames
// (a black screen on Kitty and Ghostty). The switch clear must reset SGR before
// erasing, land before the Kitty frame, and reset the Block differ.
func TestFPSBlockToKittyClearsBeforeFrameAndResetsDiff(t *testing.T) {
	st := NewState(8, 4)
	st.SetEnabled([]Backend{BackendBlock, BackendKitty})
	diff := &block.GridDiff{}
	st.SetDiff(diff)
	blockFrame := render.Frame{Img: image.NewRGBA(image.Rect(0, 0, 16, 16))}
	var blockOut bytes.Buffer
	if err := st.RenderStreamFrame(blockFrame, &blockOut); err != nil {
		t.Fatalf("seed Block diff: %v", err)
	}
	if !strings.Contains(blockOut.String(), "48;2;") {
		t.Fatalf("seed Block frame emitted no background SGR: %q", blockOut.String())
	}
	var unchanged bytes.Buffer
	if err := st.RenderStreamFrame(blockFrame, &unchanged); err != nil {
		t.Fatalf("render unchanged Block frame: %v", err)
	}
	if unchanged.Len() != 0 {
		t.Fatalf("unchanged Block frame wrote %d bytes, want 0", unchanged.Len())
	}

	out := &syncBuf{}
	eng := &fakeEngine{frames: make(chan render.Frame, 1)}
	done := make(chan struct{})
	defer close(done)
	ctl := newControl(eng, done)
	writer := newStreamWriter(out)
	s := &streamSession{
		eng: eng, st: &st, tty: out, ctl: ctl, diff: diff, writer: writer,
		fps: &fpsMeter{window: fpsWindow, start: time.Now()},
	}
	s.firstDrawn.Store(true)
	s.handleKey(keyEvent{act: actionCycleBackend})
	if st.Backend != BackendKitty {
		t.Fatalf("backend after Alt+R = %v, want Kitty", st.Backend)
	}

	kittyFrame := render.Frame{EncodedPNG: encodedPNG(t, image.NewRGBA(image.Rect(0, 0, 16, 16)))}
	var assembled bytes.Buffer
	if _, err := s.assemble(&assembled, kittyFrame); err != nil {
		t.Fatalf("assemble Kitty frame after clear: %v", err)
	}
	if !strings.Contains(assembled.String(), "z=-1073741825") {
		t.Fatal("Kitty frame after Block clear lacks FPS z-index")
	}
	writer.send(writeItem{buf: &assembled})
	writer.stop()
	s.writer = nil
	got := out.String()
	clearAt, kittyAt := strings.Index(got, clearScreen), strings.Index(got, "\x1b_G")
	if clearAt < 0 || kittyAt < 0 || clearAt > kittyAt {
		t.Fatalf("Block-to-Kitty order clear=%d Kitty=%d", clearAt, kittyAt)
	}
	if !strings.HasSuffix(got[:clearAt], "\x1b[0m") {
		t.Fatalf("Block-to-Kitty clear erases with the Block SGR background still active: %q", got)
	}

	st.Backend = BackendBlock
	var repainted bytes.Buffer
	if err := st.RenderStreamFrame(blockFrame, &repainted); err != nil {
		t.Fatalf("render Block frame after reset: %v", err)
	}
	if repainted.Len() == 0 {
		t.Fatal("Block diff was not reset before entering FPS Kitty")
	}
}
