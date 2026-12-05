package viewer

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wimpysworld/nyala/internal/kittyinterop"
	"github.com/wimpysworld/nyala/internal/render"
	"github.com/wimpysworld/nyala/internal/render/block"
)

func TestTmuxKittyPNGWireAndPlacement(t *testing.T) {
	st := NewState(3, 3)
	st.Backend = BackendKitty
	st.kittyTmux = true
	st.kittyTransport = KittyTransportSHM
	if st.kittySHMLive() {
		t.Fatal("tmux Kitty tried shared memory")
	}

	// Incompressible pixel data reliably forces multiple APC chunks.
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	rng := rand.NewChaCha8([32]byte{1, 2, 3})
	_, _ = rng.Read(img.Pix)
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	frame := render.Frame{EncodedPNG: encodedPNG(t, img)}
	var output bytes.Buffer
	if err := st.RenderStreamFrame(frame, &output); err != nil {
		t.Fatal(err)
	}
	apcs, plain, count := splitTmuxKittyTestWire(t, output.String())
	if count < 2 {
		t.Fatalf("expected separately wrapped continuation chunks, got %d", count)
	}
	term, err := kittyinterop.Decode(apcs)
	if err != nil {
		t.Fatal(err)
	}
	if len(term.Events) != 1 || term.Events[0].ID != st.kittyID || len(term.Events[0].Chunks) != count {
		t.Fatal("decoded Kitty events do not match the wrapped transmission")
	}
	opts := term.Events[0].Chunks[0].Options
	if opts["U"] != "1" || opts["c"] != "3" || opts["r"] != "2" {
		t.Fatalf("expected 3x2 virtual placement, got %v", opts)
	}
	got := term.Images[st.kittyID]
	if got == nil || got.Bounds() != img.Bounds() || !bytes.Equal(got.Pix, img.Pix) {
		t.Fatal("decoded tmux Kitty image differs from the input PNG")
	}
	const cells = "\x1b[1;1H\U0010EEEE\u0305\u0305\U0010EEEE\u0305\u030D\U0010EEEE\u0305\u030E" +
		"\x1b[2;1H\U0010EEEE\u030D\u0305\U0010EEEE\u030D\u030D\U0010EEEE\u030D\u030E"
	id := st.kittyID
	want := fmt.Sprintf("\x1b[?7h\x1b[38;2;%d;%d;%dm", id>>16, id>>8&255, id&255) + cells + "\x1b[H\x1b[?7l\x1b[0m"
	if plain != want {
		t.Fatalf("placeholder grid = %q, want %q", plain, want)
	}
}

func TestTmuxKittyScopedLifecycle(t *testing.T) {
	st := NewState(2, 2)
	st.Backend = BackendKitty
	st.kittyTmux = true
	st.kittyTmuxPaint = newTmuxKittyPlacement()
	first, second := st.kittyTmuxPaint.ids[0], st.kittyTmuxPaint.ids[1]
	if first == second || first <= 255 || second <= 255 || first > 0xffffff || second > 0xffffff {
		t.Fatalf("invalid tmux Kitty image IDs: %d, %d", first, second)
	}
	frame := render.Frame{EncodedPNG: encodedPNG(t, solidImageSize(8, 8, color.RGBA{R: 0x31, A: 0xff}))}
	var out bytes.Buffer
	if err := st.RenderStreamFrame(frame, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := st.RenderStreamFrame(frame, &out); err != nil {
		t.Fatal(err)
	}
	apcs, _, count := splitTmuxKittyTestWire(t, out.String())
	cmds := kittyCommands(string(apcs))
	if count != 2 || len(cmds) != 2 {
		t.Fatal("second frame must transmit and then delete one image")
	}
	if !hasOpt(cmds[0], "a=T") || !hasOpt(cmds[0], "U=1") || !hasOpt(cmds[0], "i="+strconv.Itoa(second)) {
		t.Fatal("second frame did not transmit a virtual placement under its own ID")
	}
	assertDelete(t, cmds[1], strconv.Itoa(first))

	out.Reset()
	st.Resize(2, 1)
	if err := st.resetKitty(&out); err != nil {
		t.Fatal(err)
	}
	apcs, plain, count := splitTmuxKittyTestWire(t, out.String())
	cmds = kittyCommands(string(apcs))
	if count != 2 || len(cmds) != 2 || plain != "" || st.kittyID != 0 {
		t.Fatal("Kitty reset must only delete the two live IDs")
	}
	assertDelete(t, cmds[0], strconv.Itoa(first))
	assertDelete(t, cmds[1], strconv.Itoa(second))
}

func TestTmuxKittyTTYTracksWrittenPaint(t *testing.T) {
	frame := render.Frame{EncodedPNG: encodedPNG(t, solidImageSize(8, 8, color.RGBA{R: 0x31, A: 0xff}))}
	for _, tc := range []struct {
		name       string
		writePaint bool
		stageReset bool
		writeReset bool
		wantClear  bool
	}{
		{name: "Kitty frame still assembled"},
		{name: "Kitty frame written", writePaint: true, wantClear: true},
		{name: "reset still assembled", writePaint: true, stageReset: true, wantClear: true},
		{name: "reset written before Block", writePaint: true, writeReset: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := NewState(2, 1)
			st.SetEnabled([]Backend{BackendKitty, BackendBlock})
			st.kittyTmux = true
			p := newTmuxKittyPlacement()
			st.kittyTmuxPaint = p

			var out bytes.Buffer
			tty := &tmuxKittyTTY{tty: &out, deletes: p.deletes}
			s := &streamSession{st: &st, tty: tty, ctl: &control{pending: make(chan captureConfig, 1)}}
			if _, err := tty.Write([]byte("Block frame")); err != nil {
				t.Fatal(err)
			}
			s.assembled = &bytes.Buffer{}
			if _, err := s.assemble(s.assembled, frame); err != nil {
				t.Fatal(err)
			}
			s.writer = newStreamWriter(tty)
			if tc.writePaint {
				s.flushAssembled()
			}
			if tc.writeReset {
				s.cycleBackend(false)
			}
			s.writer.stop()
			if tc.stageReset {
				var reset bytes.Buffer
				if err := s.resetKitty(&reset); err != nil || reset.Len() == 0 {
					t.Fatalf("assemble reset: %v, %d bytes", err, reset.Len())
				}
			}
			if tc.writeReset {
				if _, err := tty.Write([]byte("next Block frame")); err != nil {
					t.Fatal(err)
				}
			}

			start := out.Len()
			tty.finish("restore")
			apcs, plain, count := splitTmuxKittyTestWire(t, out.String()[start:])
			if !tc.wantClear {
				if count != 0 || plain != "restore" {
					t.Fatalf("unexpected Kitty cleanup: %q", out.String()[start:])
				}
				return
			}
			cmds := kittyCommands(string(apcs))
			if count != 2 || len(cmds) != 2 || plain != sgrReset+clearScreen+"restore" {
				t.Fatalf("expected scoped Kitty cleanup before restore, got %q", out.String()[start:])
			}
			assertDelete(t, cmds[0], strconv.Itoa(p.ids[0]))
			assertDelete(t, cmds[1], strconv.Itoa(p.ids[1]))
		})
	}
}

func TestTmuxKittyPlaceholderBounds(t *testing.T) {
	const limit = 297
	if !tmuxKittyGridFits(limit, limit) || tmuxKittyGridFits(limit+1, 1) || tmuxKittyGridFits(1, limit+1) || tmuxKittyGridFits(0, 1) {
		t.Fatal("tmux Kitty grid limits differ from the protocol table")
	}
	last := "\U0010EEEE\U0001D244\U0001D244"
	cells := string(appendTmuxKittyCells(nil, 0x123456, limit, limit))
	if strings.Count(cells, "\U0010EEEE") != limit*limit || !strings.HasSuffix(cells, last+"\x1b[H\x1b[?7l\x1b[0m") {
		t.Fatal("last protocol table entry did not place the bottom-right cell")
	}
	st := NewState(limit+1, 1)
	st.Backend = BackendKitty
	st.kittyTmux = true
	var out bytes.Buffer
	err := st.RenderStreamFrame(render.Frame{EncodedPNG: "ignored"}, &out)
	if err == nil || !strings.Contains(err.Error(), "use --backend block") || out.Len() != 0 {
		t.Fatalf("oversized placement error = %v, terminal bytes = %d", err, out.Len())
	}
}

func TestTmuxKittyTTYStopsWritesAfterCleanup(t *testing.T) {
	var out bytes.Buffer
	writer := &tmuxKittyTTY{tty: &out}
	if _, err := writer.Write([]byte("frame")); err != nil {
		t.Fatal(err)
	}
	writer.finish("cleanup")
	if _, err := writer.Write([]byte("stale")); !errors.Is(err, io.ErrClosedPipe) || out.String() != "framecleanup" {
		t.Fatalf("after cleanup output = %q, write error = %v", out.String(), err)
	}
}

// TestTmuxKittyPIDScopedIDsAndCleanup catches image ID collisions between
// concurrent tmux panes and leaked or globally deleted host-terminal images
// across frame swaps, resizes, backend switches, and mid-stream errors.
func TestTmuxKittyPIDScopedIDsAndCleanup(t *testing.T) {
	seen := make(map[int]int)
	for _, pid := range []int{1, 2, 1000, 1001, 4194303} {
		p := newTmuxKittyPlacementForPID(pid)
		wantBase := 0x800000 | ((pid & 0x3fffff) << 1)
		if p.ids[0] != wantBase || p.ids[1] != wantBase|1 {
			t.Fatalf("pid %d IDs = %#x, want [%#x %#x]", pid, p.ids, wantBase, wantBase|1)
		}
		for _, id := range p.ids {
			if id <= 255 || id > 0xffffff {
				t.Fatalf("pid %d ID %#x out of 24-bit colour range", pid, id)
			}
			if other, dup := seen[id]; dup {
				t.Fatalf("pid %d collided with pid %d on ID %#x", pid, other, id)
			}
			seen[id] = pid
		}
	}

	pA := newTmuxKittyPlacementForPID(1234)
	pB := newTmuxKittyPlacementForPID(5678)
	allowed := map[string]bool{
		strconv.Itoa(pA.ids[0]): true,
		strconv.Itoa(pA.ids[1]): true,
	}
	assertOnlyOwnDeletes := func(t *testing.T, wire string, wantDeletes int) {
		t.Helper()
		if strings.Contains(wire, "d=a") {
			t.Fatalf("global delete d=a leaked into tmux Kitty wire: %q", wire)
		}
		apcs, _, _ := splitTmuxKittyTestWire(t, wire)
		deletes := 0
		for _, cmd := range kittyCommands(string(apcs)) {
			if !hasOpt(cmd, "a=d") {
				continue
			}
			deletes++
			if !hasOpt(cmd, "d=I") {
				t.Fatalf("delete command %q missing d=I", cmd)
			}
			id, ok := kittyResponseImageID(cmd)
			if !ok || !allowed[id] {
				t.Fatalf("delete command %q targeted foreign ID (pane B owns %v)", cmd, pB.ids)
			}
		}
		if deletes != wantDeletes {
			t.Fatalf("delete count = %d, want %d", deletes, wantDeletes)
		}
	}

	frame := render.Frame{EncodedPNG: encodedPNG(t, solidImageSize(8, 8, color.RGBA{R: 0x31, A: 0xff}))}
	st := NewState(3, 2)
	st.SetEnabled([]Backend{BackendKitty, BackendBlock})
	st.kittyTmux = true
	st.kittyTmuxPaint = pA

	var out bytes.Buffer
	fw := &partialFailWriter{w: &out}
	tty := &tmuxKittyTTY{tty: fw, deletes: pA.deletes}
	ctl := &control{pending: make(chan captureConfig, 1)}
	s := &streamSession{st: &st, tty: tty, ctl: ctl}

	// Frame 1 then Frame 2 swap: deletes only pidA's first ID.
	var buf bytes.Buffer
	if _, err := s.assemble(&buf, frame); err != nil {
		t.Fatal(err)
	}
	if _, err := writeTerminal(tty, buf.Bytes(), s.assembledTmuxKitty); err != nil {
		t.Fatal(err)
	}
	swapStart := out.Len()
	if _, err := s.assemble(&buf, frame); err != nil {
		t.Fatal(err)
	}
	if _, err := writeTerminal(tty, buf.Bytes(), s.assembledTmuxKitty); err != nil {
		t.Fatal(err)
	}
	assertOnlyOwnDeletes(t, out.String()[swapStart:], 1)

	// Backend switch away from Kitty: deletes only pidA's two IDs.
	switchStart := out.Len()
	s.cycleBackend(false)
	assertOnlyOwnDeletes(t, out.String()[switchStart:], 2)

	// Switch back and paint one frame so the resize reset has live IDs to clear.
	s.cycleBackend(false)
	if _, err := s.assemble(&buf, frame); err != nil {
		t.Fatal(err)
	}
	if _, err := writeTerminal(tty, buf.Bytes(), s.assembledTmuxKitty); err != nil {
		t.Fatal(err)
	}
	// Resize clears only pidA's two IDs.
	resizeStart := out.Len()
	var resizeCtl bytes.Buffer
	if err := s.resetKitty(&resizeCtl); err != nil {
		t.Fatal(err)
	}
	if _, err := writeTerminal(tty, resizeCtl.Bytes(), tmuxKittyReset); err != nil {
		t.Fatal(err)
	}
	assertOnlyOwnDeletes(t, out.String()[resizeStart:], 2)

	// A partial frame write that fails mid-stream must still mark Kitty painted
	// so teardown deletes pidA's IDs on finish.
	if _, err := s.assemble(&buf, frame); err != nil {
		t.Fatal(err)
	}
	midStreamErr := errors.New("mid-stream write failed")
	fw.failNext = 16
	fw.err = midStreamErr
	if n, err := writeTerminal(tty, buf.Bytes(), s.assembledTmuxKitty); n == 0 || !errors.Is(err, midStreamErr) {
		t.Fatalf("mid-stream write = (%d, %v), want partial write with %v", n, err, midStreamErr)
	}
	exitStart := out.Len()
	tty.finish("restore")
	assertOnlyOwnDeletes(t, out.String()[exitStart:], 2)
}

type partialFailWriter struct {
	w        io.Writer
	failNext int
	err      error
}

func (f *partialFailWriter) Write(p []byte) (int, error) {
	if f.failNext > 0 {
		n := min(f.failNext, len(p))
		f.failNext = 0
		written, _ := f.w.Write(p[:n])
		return written, f.err
	}
	return f.w.Write(p)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestTmuxKittyFocusInProbeRetry catches permanent fallback when launched in an
// unfocused tmux pane, leaked DEC mode 1004 focus reporting, missing tmuxKittyTTY
// cleanup after promotion, and repeated probe spam on subsequent focus events.
func TestTmuxKittyFocusInProbeRetry(t *testing.T) {
	t.Run("promotes on focus-in OK and cleans up on teardown", func(t *testing.T) {
		eng := &switchOpEngine{fakeEngine: fakeEngine{frames: make(chan render.Frame, 2)}}
		done := make(chan struct{})
		defer close(done)
		ctl := newControl(eng, done)

		st := NewState(6, 3)
		st.mux = muxTmux
		st.SetEnabled([]Backend{BackendBlock})
		st.tmuxKittyProbePending = true
		p := newTmuxKittyPlacementForPID(2468)
		st.kittyTmuxPaint = p

		// Startup mode sequence arms DEC 1004 only while pending.
		if !strings.Contains(sessionEnterModes(&st), enableFocusReporting) {
			t.Fatal("pending tmux Kitty session did not enable DEC mode 1004")
		}
		plainSt := NewState(6, 3)
		if strings.Contains(sessionEnterModes(&plainSt), enableFocusReporting) {
			t.Fatal("non-pending session unexpectedly enabled DEC mode 1004")
		}
		if strings.Contains(sessionExitModes(&plainSt, false, true, false), disableFocusReporting) {
			t.Fatal("non-pending teardown unexpectedly emitted mode 1004 disable")
		}

		out := &syncBuffer{}
		tty := &tmuxKittyTTY{tty: out, deletes: p.deletes}
		diff := &block.GridDiff{}
		st.SetDiff(diff)
		s := &streamSession{eng: eng, st: &st, tty: tty, ctl: ctl, diff: diff}

		keys := make(chan keyEvent, 8)
		loopErr := make(chan error, 1)
		go func() {
			loopErr <- s.loop(nil, keys)
		}()

		// First CSI I sends one wrapped direct probe and disables mode 1004.
		keys <- keyEvent{focusIn: true}
		wantProbe := tmuxKittyDirectProbe()
		if !waitFor(2*time.Second, func() bool { return strings.Contains(out.String(), wantProbe) }) {
			t.Fatalf("focus-in did not send wrapped direct probe; output = %q", out.String())
		}
		// Second CSI I must never re-probe.
		keys <- keyEvent{focusIn: true}
		// Kitty ;OK reply promotes BackendKitty and restarts capture.
		keys <- keyEvent{apc: "i=31;OK"}
		if !waitFor(2*time.Second, func() bool {
			for _, cfg := range eng.calls() {
				if cfg.backend == BackendKitty && !cfg.kittySHM {
					return true
				}
			}
			return false
		}) {
			t.Fatalf("focus-in OK did not restart capture on direct Kitty; calls = %v", eng.calls())
		}

		// Paint one Kitty frame so tmuxKittyTTY records active Kitty paint state.
		frame := render.Frame{EncodedPNG: encodedPNG(t, solidImageSize(8, 8, color.RGBA{G: 0x99, A: 0xff}))}
		eng.frames <- frame
		if !waitFor(2*time.Second, func() bool { return strings.Contains(out.String(), "\U0010EEEE") }) {
			t.Fatalf("promoted Kitty frame did not paint placeholders; output = %q", out.String())
		}

		keys <- keyEvent{b: keyQuitCtrlQ}
		if err := <-loopErr; err != nil {
			t.Fatalf("loop returned error: %v", err)
		}

		wireBeforeExit := out.String()
		if got := strings.Count(wireBeforeExit, wantProbe); got != 1 {
			t.Fatalf("wrapped probe count = %d, want 1", got)
		}
		if !strings.Contains(wireBeforeExit, disableFocusReporting) {
			t.Fatal("mode 1004 was not disabled upon focus-in probe resolution")
		}
		if !st.kittyTmux || st.tmuxKittyProbePending || st.Backend != BackendKitty || !slices.Equal(st.Enabled, []Backend{BackendKitty, BackendBlock}) {
			t.Fatalf("post-promotion state: kittyTmux=%t pending=%t backend=%v enabled=%v",
				st.kittyTmux, st.tmuxKittyProbePending, st.Backend, st.Enabled)
		}

		exitStart := len(wireBeforeExit)
		tty.finish(sessionExitModes(&st, true, true, true))
		exitWire := out.String()[exitStart:]
		if !strings.Contains(exitWire, disableFocusReporting) {
			t.Fatal("teardown did not disable DEC mode 1004")
		}
		if strings.Contains(exitWire, "d=a") {
			t.Fatalf("teardown emitted global delete d=a: %q", exitWire)
		}
		apcs, _, count := splitTmuxKittyTestWire(t, exitWire)
		cmds := kittyCommands(string(apcs))
		if count != 2 || len(cmds) != 2 {
			t.Fatalf("teardown emitted %d Kitty deletes, want 2 scoped deletes", len(cmds))
		}
		assertDelete(t, cmds[0], strconv.Itoa(p.ids[0]))
		assertDelete(t, cmds[1], strconv.Itoa(p.ids[1]))
	})

	t.Run("waitForNavigate honours focus-in and forced backend stays active", func(t *testing.T) {
		eng := &switchOpEngine{}
		st := NewState(6, 3)
		st.SetEnabled([]Backend{BackendBlock})
		st.tmuxKittyProbePending = true
		p := newTmuxKittyPlacementForPID(3579)
		st.kittyTmuxPaint = p

		var out bytes.Buffer
		tty := &tmuxKittyTTY{tty: &out, deletes: p.deletes}
		s := &streamSession{eng: eng, st: &st, tty: tty, forcedBackend: true}

		keys := make(chan keyEvent)
		navigated := make(chan error, 1)
		errCh := make(chan error, 1)
		go func() {
			errCh <- s.waitForNavigate(nil, keys, navigated)
		}()
		keys <- keyEvent{focusIn: true}
		keys <- keyEvent{apc: "i=31;OK"}
		// Barrier send guarantees waitForNavigate finished handling the APC
		// before navigated becomes ready.
		keys <- keyEvent{}
		navigated <- nil
		if err := <-errCh; err != nil {
			t.Fatalf("waitForNavigate: %v", err)
		}
		if !st.kittyTmux || st.tmuxKittyProbePending || st.Backend != BackendBlock || !slices.Equal(st.Enabled, []Backend{BackendKitty, BackendBlock}) {
			t.Fatalf("forced-backend promotion state: kittyTmux=%t pending=%t backend=%v enabled=%v",
				st.kittyTmux, st.tmuxKittyProbePending, st.Backend, st.Enabled)
		}
		if strings.Count(out.String(), tmuxKittyDirectProbe()) != 1 || !strings.Contains(out.String(), disableFocusReporting) {
			t.Fatalf("waitForNavigate output missing probe or mode 1004 disable: %q", out.String())
		}
		// Never painted Kitty, so teardown writes no Kitty deletes.
		exitStart := out.Len()
		tty.finish(sessionExitModes(&st, false, true, true))
		if _, _, count := splitTmuxKittyTestWire(t, out.String()[exitStart:]); count != 0 {
			t.Fatalf("unpainted teardown emitted %d Kitty commands, want 0", count)
		}
	})
}

func splitTmuxKittyTestWire(t *testing.T, wire string) (apcs []byte, plain string, count int) {
	t.Helper()
	const outerIntro = "\x1bPtmux;"
	const end = "\x1b\x1b\\\x1b\\"
	var cells strings.Builder
	for {
		text, tail, found := strings.Cut(wire, outerIntro)
		cells.WriteString(text)
		if !found {
			break
		}
		command, rest, ok := strings.Cut(tail, end)
		if !ok || !strings.HasPrefix(command, "\x1b\x1b_G") || strings.ContainsRune(command[4:], '\x1b') {
			t.Fatal("malformed tmux wrapper or multiple APCs in one wrapper")
		}
		apcs = append(apcs, command[1:]...)
		apcs = append(apcs, "\x1b\\"...)
		count++
		wire = rest
	}
	if strings.Contains(cells.String(), "\x1b_G") {
		t.Fatal("an unwrapped Kitty command leaked into tmux text")
	}
	return apcs, cells.String(), count
}
