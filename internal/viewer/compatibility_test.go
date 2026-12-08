package viewer

import (
	"bytes"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/wimpysworld/nyala/internal/render"
	"github.com/wimpysworld/nyala/internal/render/block"
)

// TestFootSixelSyncUpdateCompatibility pins the XTVERSION compatibility
// decision: Foot alone disables the fence, including its parenthesised version
// reply, while an absent identity and other terminal names retain normal
// synchronised updates.
func TestFootSixelSyncUpdateCompatibility(t *testing.T) {
	cases := []struct {
		termID string
		want   bool
	}{
		{"foot(1.27.0)", true},
		{"FOOT(1.27.0-extra)", true},
		{"foot", true},
		{"foot-extra 1.27.0", false},
		{"football 1.0", false},
		{"WezTerm 20240203", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := disableSixelSyncUpdates(tc.termID); got != tc.want {
			t.Fatalf("disableSixelSyncUpdates(%q) = %v, want %v", tc.termID, got, tc.want)
		}
	}
}

// TestITerm2SyncUpdateCompatibility catches DEC 2026 staying enabled on iTerm2
// for BackendITerm2 (where temporaryDoubleBuffer.savedState races with
// releaseOverwrittenImagesIn and flashes brown placeholders), BackendBlock, or
// BackendSixel (where back-to-back 2026h/2026l markers stall Metal redraws
// behind a frozen savedState), or leaking onto Kitty or non-iTerm2 terminals.
func TestITerm2SyncUpdateCompatibility(t *testing.T) {
	cases := []struct {
		name    string
		termID  string
		environ []string
		want    bool
	}{
		{"XTVERSION iTerm2", "iTerm2 3.6.10", nil, true},
		{"XTVERSION overrides env", "WezTerm 20240203", []string{"TERM_PROGRAM=iTerm.app"}, false},
		{"TERM_PROGRAM fallback", "", []string{"TERM_PROGRAM=iTerm.app"}, true},
		{"LC_TERMINAL fallback", "", []string{"LC_TERMINAL=iTerm2"}, true},
		{"unrelated terminal", "", []string{"TERM_PROGRAM=ghostty"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compat := resolveTerminalCompatibility(tc.termID, tc.environ)
			if compat.iterm2SyncUpdatesDisabled != tc.want {
				t.Fatalf("iterm2SyncUpdatesDisabled = %v, want %v", compat.iterm2SyncUpdatesDisabled, tc.want)
			}
			st := NewState(40, 12)
			st.compat = compat
			for _, backend := range []Backend{BackendITerm2, BackendBlock, BackendSixel} {
				st.Backend = backend
				if st.syncUpdatesEnabled() == tc.want {
					t.Fatalf("%v syncUpdatesEnabled() = %v, want %v", backend, st.syncUpdatesEnabled(), !tc.want)
				}
			}
			st.Backend = BackendKitty
			if !st.syncUpdatesEnabled() {
				t.Fatal("BackendKitty must retain DEC 2026 on iTerm2")
			}
		})
	}

	// Verify assembled iTerm2 and Block frames on iTerm2 omit DEC 2026 markers.
	st := NewState(40, 12)
	st.Backend = BackendITerm2
	st.setTerminalCompatibility("iTerm2 3.6.10", nil)
	diff := &block.GridDiff{}
	st.SetDiff(diff)
	sess := &streamSession{st: &st, diff: diff}
	sess.firstDrawn.Store(true)
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	if _, err := sess.assemble(&buf, render.Frame{EncodedPNG: encodedJPEG(t, img)}); err != nil {
		t.Fatalf("assemble(iTerm2) error = %v", err)
	}
	out := buf.Bytes()
	if bytes.Contains(out, []byte(beginSyncUpdate)) || bytes.Contains(out, []byte(endSyncUpdate)) {
		t.Fatalf("iTerm2 frame on iTerm2 carried DEC 2026 markers: %q", out[:min(len(out), 32)])
	}
	if !bytes.HasPrefix(out, []byte(cursorHome+"\x1b]1337;File=")) {
		t.Fatalf("iTerm2 frame prefix = %q, want cursorHome + OSC 1337", out[:min(len(out), 32)])
	}

	st.Backend = BackendBlock
	buf.Reset()
	if _, err := sess.assemble(&buf, render.Frame{Img: image.NewRGBA(image.Rect(0, 0, 16, 16))}); err != nil {
		t.Fatalf("assemble(Block) error = %v", err)
	}
	blockOut := buf.Bytes()
	if bytes.Contains(blockOut, []byte(beginSyncUpdate)) || bytes.Contains(blockOut, []byte(endSyncUpdate)) {
		t.Fatalf("Block frame on iTerm2 carried DEC 2026 markers: %q", blockOut[:min(len(blockOut), 32)])
	}
}

// TestITerm2AdaptivePaletteCompatibility catches live OSC 4 adaptive palette
// refits staying enabled on iTerm2 (where asynchronous main-thread colour-table
// updates stall the UI and flash wrong palettes against re-indexed Block cells)
// or disabling adaptive palettes on unaffected terminals.
func TestITerm2AdaptivePaletteCompatibility(t *testing.T) {
	st := NewState(40, 12)
	st.Backend = BackendBlock
	st.paletteQueryOK = true
	st.automaticColourFallback = true
	st.Colour = ColourTrue
	st.setTerminalCompatibility("iTerm2 3.6.10", nil)
	sess := &streamSession{st: &st}
	if sess.writePressureEligible() {
		t.Fatal("iTerm2 must not degrade True Colour Block to adaptive OSC 4 under write pressure")
	}

	st.Colour = ColourXTerm256
	if st.adaptivePaletteActive() {
		t.Fatal("iTerm2 must disable adaptive OSC 4 palette in xterm-256 mode")
	}
	if changed, _ := st.togglePalettePolicy(); changed {
		t.Fatal("iTerm2 must reject toggling adaptive OSC 4 palette")
	}
	if snap := st.capabilitySnapshot("dev", "Chrome", render.WebGLState{}); snap.Colour.Adaptive {
		t.Fatal("iTerm2 capabilitySnapshot must report non-adaptive colour")
	}

	st.setTerminalCompatibility("ghostty 1.4.0", nil)
	if !st.adaptivePaletteActive() {
		t.Fatal("Ghostty must retain adaptive OSC 4 palette in xterm-256 mode")
	}
	st.Colour = ColourTrue
	if !sess.writePressureEligible() {
		t.Fatal("Ghostty must retain write-pressure adaptive colour fallback")
	}
}

// TestITerm2VersionCompatibility catches broken XTVERSION version thresholds
// for iTerm2 < 3.7.0 OSC 1337 pacing and iTerm2 < 3.7.3 Kitty GPU texture-leak
// exclusion, or unintended throttling on iTerm2 3.7+ and other terminals.
func TestITerm2VersionCompatibility(t *testing.T) {
	cases := []struct {
		name      string
		termID    string
		environ   []string
		wantPace  bool
		wantNoKit bool
	}{
		{"iTerm2 3.6.0beta1", "iTerm2 3.6.0beta1", nil, true, true},
		{"iTerm2 3.6beta1", "iTerm2 3.6beta1", nil, true, true},
		{"iTerm2 3.6.10", "iTerm2 3.6.10", nil, true, true},
		{"iTerm2 3.7.0", "iTerm2 3.7.0", nil, false, true},
		{"iTerm2 3.7.2beta1", "iTerm2 3.7.2beta1", nil, false, true},
		{"iTerm2 3.7.2", "iTerm2 3.7.2", nil, false, true},
		{"iTerm2 3.7.3", "iTerm2 3.7.3", nil, false, false},
		{"iTerm2 3.7.9-beta1", "iTerm2 3.7.9-beta1", nil, false, false},
		{"WezTerm overrides iTerm env", "WezTerm 20240203", []string{"TERM_PROGRAM=iTerm.app"}, false, false},
		{"TERM_PROGRAM fallback", "", []string{"TERM_PROGRAM=iTerm.app"}, true, true},
		{"LC_TERMINAL fallback", "", []string{"LC_TERMINAL=iTerm2"}, true, true},
		{"Ghostty unaffected", "ghostty 1.4.0", nil, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compat := resolveTerminalCompatibility(tc.termID, tc.environ)
			if compat.iterm2PacingRequired != tc.wantPace {
				t.Fatalf("iterm2PacingRequired = %v, want %v", compat.iterm2PacingRequired, tc.wantPace)
			}
			if compat.iterm2KittyDisabled != tc.wantNoKit {
				t.Fatalf("iterm2KittyDisabled = %v, want %v", compat.iterm2KittyDisabled, tc.wantNoKit)
			}
		})
	}

	// iTerm2 3.6.10 excludes Kitty and falls through to iTerm2, while 3.7.3+ keeps Kitty first.
	detected := probeResult{Kitty: true, ITerm2: true}
	oldBackends := enabledBackends(detected, resolveTerminalCompatibility("iTerm2 3.6.10", nil))
	if len(oldBackends) != 2 || oldBackends[0] != BackendITerm2 || oldBackends[1] != BackendBlock {
		t.Fatalf("iTerm2 3.6.10 backends = %v, want [iterm2 block]", oldBackends)
	}
	newBackends := enabledBackends(detected, resolveTerminalCompatibility("iTerm2 3.7.3", nil))
	if len(newBackends) != 3 || newBackends[0] != BackendKitty || newBackends[1] != BackendITerm2 || newBackends[2] != BackendBlock {
		t.Fatalf("iTerm2 3.7.3 backends = %v, want [kitty iterm2 block]", newBackends)
	}

	st := NewState(40, 12)
	st.setTerminalCompatibility("iTerm2 3.6.10", nil)
	st.SetEnabled(oldBackends)
	if err := st.validateForcedBackend(ModeKitty); err == nil || !strings.Contains(err.Error(), "3.7.3") {
		t.Fatalf("forced Kitty on iTerm2 3.6.10 error = %v, want 3.7.3 message", err)
	}

	// Post-write settle gate activates only when iterm2PacingRequired is set.
	st.Backend = BackendITerm2
	sess := &streamSession{st: &st}
	sess.assembledITerm2Paced = true
	sess.markITerm2Handoff()
	if !sess.iterm2Gated() {
		t.Fatal("iTerm2 3.6.10 must gate while write is in flight")
	}
	sess.recordITerm2WriteDone(15 * time.Millisecond)
	if !sess.iterm2Gated() {
		t.Fatal("iTerm2 3.6.10 must gate during post-write settle window")
	}
	if got := iterm2SettleDelay(7 * time.Millisecond); got != iterm2MinSettle {
		t.Fatalf("iterm2SettleDelay(7ms) = %s, want %s", got, iterm2MinSettle)
	}
	if got := iterm2SettleDelay(17 * time.Millisecond); got != 68*time.Millisecond {
		t.Fatalf("iterm2SettleDelay(17ms) = %s, want 68ms", got)
	}
	if got := iterm2SettleDelay(time.Second); got != iterm2MaxSettle {
		t.Fatalf("iterm2SettleDelay(1s) = %s, want %s", got, iterm2MaxSettle)
	}

	st.setTerminalCompatibility("iTerm2 3.7.0", nil)
	if sess.iterm2Gated() {
		t.Fatal("iTerm2 3.7.0 must not be gated by iterm2Gated")
	}
}

func TestRio04XTVERSIONRange(t *testing.T) {
	cases := []struct {
		identity string
		want     bool
	}{
		{"Rio 0.3.9", false},
		{"Rio 0.4.0", true},
		{"Rio 0.4.7", true},
		{"rio v0.4.9-beta.1", true},
		{"Rio 0.5.0", false},
		{"Rio", false},
		{"WezTerm 0.4.7", false},
	}
	for _, tc := range cases {
		t.Run(tc.identity, func(t *testing.T) {
			if got := rio04XTVERSION(tc.identity); got != tc.want {
				t.Fatalf("rio04XTVERSION(%q) = %v, want %v", tc.identity, got, tc.want)
			}
		})
	}
}

func TestRioCompatibilityIdentityPriorityAndFallback(t *testing.T) {
	cases := []struct {
		name     string
		termID   string
		environ  []string
		wantRio4 bool
	}{
		{"XTVERSION affected", "Rio 0.4.7", nil, true},
		{"XTVERSION fixed overrides Rio env", "Rio 0.5.0", []string{"TERM_PROGRAM=rio"}, false},
		{"other XTVERSION overrides Rio env", "WezTerm 20240203", []string{"TERM=rio"}, false},
		{"TERM_PROGRAM fallback", "", []string{"TERM_PROGRAM=rio"}, true},
		{"TERM fallback", "", []string{"TERM=rio"}, true},
		{"multiplexer keeps fallback", "", []string{"TMUX=/tmp/tmux", "TERM=screen-256color", "TERM_PROGRAM=rio"}, true},
		{"unrelated terminal", "", []string{"TERM=xterm-256color"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveTerminalCompatibility(tc.termID, tc.environ)
			if got.rio04 != tc.wantRio4 {
				t.Fatalf("Rio policy = %v, want %v", got.rio04, tc.wantRio4)
			}
		})
	}
}

func TestRioBackendCompatibility(t *testing.T) {
	detected := probeResult{Kitty: true, Sixel: true}
	normal := enabledBackends(detected, terminalCompatibility{})
	if len(normal) != 3 || normal[0] != BackendKitty || normal[1] != BackendSixel || normal[2] != BackendBlock {
		t.Fatalf("normal backends = %v, want Kitty, Sixel, Block", normal)
	}

	rio := enabledBackends(detected, terminalCompatibility{rio04: true})
	if len(rio) != 2 || rio[0] != BackendKitty || rio[1] != BackendBlock {
		t.Fatalf("Rio backends = %v, want Kitty, Block", rio)
	}

	st := NewState(80, 24)
	st.compat.rio04 = true
	st.SetEnabled(rio)
	err := st.validateForcedBackend(ModeSixel)
	if err == nil || !strings.Contains(err.Error(), "Rio 0.4.x") || !strings.Contains(err.Error(), "--backend=kitty") || !strings.Contains(err.Error(), "--backend=block") {
		t.Fatalf("forced Rio Sixel error = %v", err)
	}
}

func TestRioColourCompatibility(t *testing.T) {
	compat := terminalCompatibility{rio04: true}
	if got := resolveCompatibleColour("auto", nil, ColourTrue, compat); got != ColourXTerm256 {
		t.Fatalf("Rio auto colour = %v, want xterm-256", got)
	}
	if got := resolveCompatibleColour("auto", []string{"NO_COLOR="}, ColourTrue, compat); got != ColourXTermGrey {
		t.Fatalf("Rio auto with NO_COLOR = %v, want grey", got)
	}
	if got := resolveCompatibleColour("256", nil, ColourTrue, compat); got != ColourXTerm256 {
		t.Fatalf("Rio explicit 256 = %v, want xterm-256", got)
	}
	if got := resolveCompatibleColour("truecolor", nil, ColourXTerm256, compat); got != ColourTrue {
		t.Fatalf("Rio explicit truecolor = %v, want visible for validation", got)
	}

	// Alt+R cycles every supported backend from any --backend start, so explicit
	// truecolour is rejected regardless of the starting backend, Kitty included.
	st := NewState(80, 24)
	st.compat = compat
	if err := st.validateColourCompatibility("truecolor"); err == nil || !strings.Contains(err.Error(), "truecolour Block") {
		t.Fatalf("Rio truecolor error = %v", err)
	}
	for _, colour := range []string{"auto", "256", "grey"} {
		if err := st.validateColourCompatibility(colour); err != nil {
			t.Fatalf("colour %s rejected: %v", colour, err)
		}
	}
	if err := (&State{}).validateColourCompatibility("truecolor"); err != nil {
		t.Fatalf("non-Rio truecolor rejected: %v", err)
	}
}

func TestColourCapability(t *testing.T) {
	cases := []struct {
		name     string
		flag     string
		detected ColourMode
		compat   terminalCompatibility
		isTTY    bool
		want     ColourMode
	}{
		{"auto true", "auto", ColourTrue, terminalCompatibility{}, false, ColourTrue},
		{"auto 256", "auto", ColourXTerm256, terminalCompatibility{}, false, ColourXTerm256},
		{"explicit true raises 256", "truecolor", ColourXTerm256, terminalCompatibility{}, false, ColourTrue},
		{"explicit grey keeps a 256 cap", "grey", ColourXTerm256, terminalCompatibility{}, false, ColourXTerm256},
		{"explicit lower mode keeps true cap", "grey", ColourTrue, terminalCompatibility{}, false, ColourTrue},
		{"Rio auto caps true", "auto", ColourTrue, terminalCompatibility{rio04: true}, false, ColourXTerm256},
		{"Rio assertion cannot raise true", "truecolor", ColourXTerm256, terminalCompatibility{rio04: true}, false, ColourXTerm256},
		{"TTY keeps auto 256", "auto", ColourXTerm256, terminalCompatibility{}, true, ColourXTerm256},
		{"TTY keeps auto true", "auto", ColourTrue, terminalCompatibility{}, true, ColourTrue},
		{"Rio TTY floor stays at 256", "auto", ColourXTerm256, terminalCompatibility{rio04: true}, true, ColourXTerm256},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := resolveColourCapability(c.flag, c.detected, c.compat, c.isTTY)
			if got != c.want {
				t.Fatalf("cap = %v, want %v", got, c.want)
			}
		})
	}
}

func TestConfigureColourStoresModeAndCapabilitySeparately(t *testing.T) {
	st := NewState(80, 24)
	st.configureColour("grey", []string{"NO_COLOR="}, ColourTrue, true)
	if st.Colour != ColourXTermGrey || st.colourCap != ColourTrue {
		t.Fatalf("explicit grey state = mode %v cap %v, want grey and true", st.Colour, st.colourCap)
	}

	st.configureColour("auto", []string{"NO_COLOR="}, ColourXTerm256, true)
	if st.Colour != ColourXTermGrey || st.colourCap != ColourXTerm256 {
		t.Fatalf("NO_COLOR state = mode %v cap %v, want grey and 256", st.Colour, st.colourCap)
	}

	st.configureColour("auto", nil, ColourXTerm256, false)
	if st.Colour != ColourXTerm256 || st.colourCap != ColourXTerm256 {
		t.Fatalf("non-TTY 256 state = mode %v cap %v, want 256 and 256", st.Colour, st.colourCap)
	}
	if got := st.CycleColour(false); got != ColourXTermGrey {
		t.Fatalf("non-TTY 256 forward cycle = %v, want grey", got)
	}
	if got := st.CycleColour(true); got != ColourXTerm256 {
		t.Fatalf("non-TTY 256 reverse cycle = %v, want 256", got)
	}
}

// TestRioKittyTimingUsesBarLikeAnyTerminal pins the deletion of the Rio FPS
// suppression: the fps segment lives on the bar row, outside the page image
// on every backend, so a timed Rio Kitty frame carries the below-text
// z-index and the bar fps text like any other terminal, and the meter keeps
// sampling.
func TestRioKittyTimingUsesBarLikeAnyTerminal(t *testing.T) {
	// 60 columns give the bar room for its full chrome, fps segment included.
	st := NewState(60, 4)
	st.setTerminalCompatibility("Rio 0.4.7", nil)
	st.SetEnabled([]Backend{BackendKitty, BackendBlock})
	diff := &block.GridDiff{}
	st.SetDiff(diff)
	meter := &fpsMeter{window: fpsWindow, start: time.Now()}
	s := &streamSession{st: &st, diff: diff, fps: meter}
	kittyFrame := render.Frame{
		EncodedPNG: encodedPNG(t, image.NewRGBA(image.Rect(0, 0, 8, 8))),
		AfterFCP:   true,
	}

	var kitty bytes.Buffer
	if _, err := s.assemble(&kitty, kittyFrame); err != nil {
		t.Fatalf("assemble Rio Kitty frame: %v", err)
	}
	if !strings.Contains(kitty.String(), "z=") {
		t.Fatalf("timed Rio Kitty frame lost the below-text z-index: %q", kitty.String())
	}
	if !strings.Contains(kitty.String(), "↑ ") {
		t.Fatalf("Rio Kitty frame lost the bar fps segment: %q", kitty.String())
	}
	if meter.frames != 1 {
		t.Fatalf("Rio Kitty sampled frames = %d, want 1", meter.frames)
	}

	st.CycleBackend()
	var blockOut bytes.Buffer
	blockFrame := render.Frame{Img: image.NewRGBA(image.Rect(0, 0, 16, 16)), AfterFCP: true}
	if _, err := s.assemble(&blockOut, blockFrame); err != nil {
		t.Fatalf("assemble Rio Block frame: %v", err)
	}
	if !strings.Contains(blockOut.String(), "↑ ") {
		t.Fatal("Rio Block frame lost the bar fps segment")
	}
	if meter.frames != 2 {
		t.Fatalf("sampled frames after cycling = %d, want 2", meter.frames)
	}

	var summary strings.Builder
	meter.printSummary(&summary)
	if !strings.Contains(summary.String(), "out_frames=2") {
		t.Fatalf("Rio timing summary = %q, want retained final summary", summary.String())
	}
}

// TestTitlePopIgnoredCompatibility pins the title-pop compatibility policy:
// WezTerm and Konsole parse the XTWINOPS title push and pop but do not
// restore the saved title, so teardown must follow the pop with an explicit
// neutral title. The match reads only the XTVERSION identity; TERM never
// gates the policy.
func TestTitlePopIgnoredCompatibility(t *testing.T) {
	cases := []struct {
		name    string
		termID  string
		environ []string
		want    bool
	}{
		{"wezterm", "WezTerm 20240203-110809-5046fc22", nil, true},
		{"konsole", "Konsole 23.08.5", nil, true},
		{"kitty", "kitty(0.32.2)", nil, false},
		{"foot", "foot(1.16.2)", nil, false},
		{"no identity", "", nil, false},
		{"TERM never gates", "", []string{"TERM=wezterm", "TERM_PROGRAM=WezTerm"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveTerminalCompatibility(tc.termID, tc.environ)
			if got.titlePopIgnored != tc.want {
				t.Fatalf("resolveTerminalCompatibility(%q).titlePopIgnored = %v, want %v", tc.termID, got.titlePopIgnored, tc.want)
			}
		})
	}
}
