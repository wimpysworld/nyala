package viewer

import (
	"bytes"
	"strings"
	"testing"

	"github.com/wimpysworld/nyala/internal/render"
)

// progressEngine is a fakeEngine whose load state is settable, so a test can
// drive maybeEmitProgress through repeated and changed states.
type progressEngine struct {
	fakeEngine
	load render.LoadState
}

func (e *progressEngine) LoadState() render.LoadState { return e.load }

// TestExitTerminalClearsProgress asserts the teardown clears the OSC 9;4
// indicator unconditionally, in the shape of the mode-pairing test: on every
// kitty-keyboard variant and before the first frame draws, so every exit path
// including a fatal signal clears the indicator.
func TestExitTerminalClearsProgress(t *testing.T) {
	for _, kitty := range []bool{false, true} {
		for _, drawn := range []bool{false, true} {
			teardown := exitTerminal(24, drawn, kitty, true, false)
			if !strings.Contains(teardown, progressClear) {
				t.Fatalf("exitTerminal(24, %t, %t) = %q, missing %q", drawn, kitty, teardown, progressClear)
			}
		}
	}
}

// TestMaybeEmitProgressChangeGated verifies that a changed load state writes
// once with an ST-terminated OSC 9;4 sequence, a repeated state writes nothing,
// and a further change writes again.
func TestMaybeEmitProgressChangeGated(t *testing.T) {
	eng := &progressEngine{load: render.LoadState{State: render.LoadPercentage, Percent: 30}}
	var out bytes.Buffer
	s := &streamSession{eng: eng, st: &State{}, tty: &out}

	s.maybeEmitProgress()
	const first = "\x1b]9;4;1;30\x1b\\"
	if got := out.String(); got != first {
		t.Fatalf("first change wrote %q, want %q", got, first)
	}

	s.maybeEmitProgress()
	if got := out.String(); got != first {
		t.Fatalf("repeated state wrote %q, want %q", got, first)
	}

	eng.load = render.LoadState{State: render.LoadClear}
	s.maybeEmitProgress()
	want := first + progressClear
	if got := out.String(); got != want {
		t.Fatalf("second change wrote %q, want %q", got, want)
	}
}
