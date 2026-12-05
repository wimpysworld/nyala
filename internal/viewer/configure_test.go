package viewer

import (
	"bytes"
	"os"
	"slices"
	"testing"
)

func TestConfigureBackendsSkipsHandshakeUnderScreen(t *testing.T) {
	clearMuxEnv(t)
	t.Setenv("STY", "1234.pts-0.host")

	tty := newTempTTY(t)
	st := NewState(80, 24)
	if err := configureBackends(&st, tty, 80, 24, "auto", "auto"); err != nil {
		t.Fatalf("configureBackends: %v", err)
	}

	if len(st.Enabled) != 1 || st.Enabled[0] != BackendBlock {
		t.Fatalf("enabled = %v, want [BackendBlock]", st.Enabled)
	}
	if n := ttyByteCount(t, tty); n != 0 {
		t.Fatalf("handshake wrote %d bytes; no probe must run", n)
	}
	if st.paletteQueryOK {
		t.Fatal("paletteQueryOK = true; no handshake ran, so no OSC 4 query was sent")
	}
}

// TestConfigureBackendsReducedHandshakeUnderTmuxAndZellij asserts that under
// tmux and zellij configureBackends writes exactly the reduced query batch
// (no Kitty APC probe) and, with no replies on the temp-file tty, falls to
// block only: an unanswered DA1 must never enable Sixel. The Sixel budget
// must stay unarmed too: with no XTVERSION reply the tmux version gate
// fails, so resolveTmuxSixelBudget (which would arm at least the 900 KB
// fallback, and mutates the tmux server on 3.6+) must never run. The batch
// carries no OSC 4 palette query either, so paletteQueryOK must stay false.
func TestConfigureBackendsReducedHandshakeUnderTmuxAndZellij(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"tmux", map[string]string{"TMUX": "/tmp/tmux-1000/default,123,0"}},
		{"zellij", map[string]string{"ZELLIJ": "1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearMuxEnv(t)
			for k, v := range c.env {
				t.Setenv(k, v)
			}

			tty := newTempTTY(t)
			st := NewState(80, 24)
			if err := configureBackends(&st, tty, 80, 24, "auto", "auto"); err != nil {
				t.Fatalf("configureBackends: %v", err)
			}

			if len(st.Enabled) != 1 || st.Enabled[0] != BackendBlock {
				t.Fatalf("enabled = %v, want [BackendBlock] with no replies", st.Enabled)
			}
			if st.sixelBudget.limit != 0 {
				t.Fatalf("sixel budget limit = %d, want 0: the failed version gate must skip budget arming", st.sixelBudget.limit)
			}
			wrote := readTTYBytes(t, tty)
			if !bytes.Equal(wrote, reducedQueryBytes()) {
				t.Fatalf("handshake wrote %q, want the reduced batch %q", wrote, reducedQueryBytes())
			}
			if bytes.Contains(wrote, []byte("\x1b_G")) {
				t.Fatalf("reduced handshake carried a Kitty APC probe: %q", wrote)
			}
			if bytes.Contains(wrote, []byte("\x1b]4;")) {
				t.Fatalf("reduced handshake carried an OSC 4 palette query: %q", wrote)
			}
			if st.paletteQueryOK {
				t.Fatal("paletteQueryOK = true; the reduced handshake sends no OSC 4 query")
			}
		})
	}
}

// TestConfigureBackendsRunsHandshakeWithoutMux is the skip-handshake baseline:
// with no mux env var set, configureBackends calls probeTerminal, which writes
// the query batch to the tty. A non-empty tty file proves the handshake ran, so
// the empty-file assertion under mux is meaningful, not vacuous.
func TestConfigureBackendsRunsHandshakeWithoutMux(t *testing.T) {
	clearMuxEnv(t)

	tty := newTempTTY(t)
	st := NewState(80, 24)
	if err := configureBackends(&st, tty, 80, 24, "auto", "auto"); err != nil {
		t.Fatalf("configureBackends: %v", err)
	}

	if n := ttyByteCount(t, tty); n == 0 {
		t.Fatalf("handshake wrote no bytes without mux; probeTerminal should run")
	}
}

// ttyByteCount returns the number of bytes written to the temp tty file.
func ttyByteCount(t *testing.T, f *os.File) int64 {
	t.Helper()
	info, err := f.Stat()
	if err != nil {
		t.Fatalf("stat tty: %v", err)
	}
	return info.Size()
}

// readTTYBytes returns everything written to the temp tty file.
func readTTYBytes(t *testing.T, f *os.File) []byte {
	t.Helper()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatalf("read tty: %v", err)
	}
	return data
}

// TestEnabledBackendsOrderAndCycle catches wrong Kitty -> ITerm2 -> Sixel ->
// Block selection priority or broken 4-backend Alt+R forward and reverse cycle
// wrapping.
func TestEnabledBackendsOrderAndCycle(t *testing.T) {
	all := enabledBackends(probeResult{Kitty: true, ITerm2: true, Sixel: true}, terminalCompatibility{})
	wantAll := []Backend{BackendKitty, BackendITerm2, BackendSixel, BackendBlock}
	if !slices.Equal(all, wantAll) {
		t.Fatalf("enabledBackends(all) = %v, want %v", all, wantAll)
	}

	itermAndSixel := enabledBackends(probeResult{ITerm2: true, Sixel: true}, terminalCompatibility{})
	if want := []Backend{BackendITerm2, BackendSixel, BackendBlock}; !slices.Equal(itermAndSixel, want) {
		t.Fatalf("enabledBackends(iterm2+sixel) = %v, want %v", itermAndSixel, want)
	}

	rio := enabledBackends(probeResult{ITerm2: true, Sixel: true}, terminalCompatibility{rio04: true})
	if want := []Backend{BackendITerm2, BackendBlock}; !slices.Equal(rio, want) {
		t.Fatalf("enabledBackends(rio04) = %v, want %v", rio, want)
	}

	st := NewState(80, 24)
	st.SetEnabled(all)
	if st.Backend != BackendKitty {
		t.Fatalf("initial backend = %v, want %v", st.Backend, BackendKitty)
	}
	for i, want := range []Backend{BackendITerm2, BackendSixel, BackendBlock, BackendKitty} {
		if got := st.CycleBackend(); got != want {
			t.Fatalf("forward step %d = %v, want %v", i+1, got, want)
		}
	}
	for i, want := range []Backend{BackendBlock, BackendSixel, BackendITerm2, BackendKitty} {
		if got := st.CycleBackendReverse(); got != want {
			t.Fatalf("reverse step %d = %v, want %v", i+1, got, want)
		}
	}
}

// TestConfigureBackendsExcludesITerm2UnderMultiplexers catches accidental
// transmission of OSC 1337 or env-fallback exposure of BackendITerm2 under
// tmux, zellij, screen, or herdr when iTerm2 environment variables are set.
func TestConfigureBackendsExcludesITerm2UnderMultiplexers(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "tmux with WarpTerminal and LC_TERMINAL",
			env: map[string]string{
				"TMUX":            "/tmp/tmux-1000/default,123,0",
				"TERM_PROGRAM":    "WarpTerminal",
				"LC_TERMINAL":     "iTerm2",
				"KONSOLE_VERSION": "241203",
			},
		},
		{
			name: "zellij with iTerm.app",
			env: map[string]string{
				"ZELLIJ":       "1",
				"TERM_PROGRAM": "iTerm.app",
				"LC_TERMINAL":  "iTerm2",
			},
		},
		{
			name: "screen with WezTerm",
			env: map[string]string{
				"STY":          "1234.pts-0.host",
				"TERM_PROGRAM": "WezTerm",
			},
		},
		{
			name: "herdr with iTerm.app",
			env: map[string]string{
				"HERDR_ENV":     "1",
				"HERDR_PANE_ID": "p1",
				"TERM_PROGRAM":  "iTerm.app",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearMuxEnv(t)
			t.Setenv("TERM_PROGRAM", "")
			t.Setenv("LC_TERMINAL", "")
			t.Setenv("KONSOLE_VERSION", "")
			for k, v := range c.env {
				t.Setenv(k, v)
			}

			tty := newTempTTY(t)
			st := NewState(80, 24)
			if err := configureBackends(&st, tty, 80, 24, "auto", "auto"); err != nil {
				t.Fatalf("configureBackends: %v", err)
			}
			wrote := readTTYBytes(t, tty)
			if bytes.Contains(wrote, []byte("\x1b]1337;")) {
				t.Fatalf("multiplexer handshake sent OSC 1337: %q", wrote)
			}
			if slices.Contains(st.Enabled, BackendITerm2) {
				t.Fatalf("enabled = %v must exclude BackendITerm2 under multiplexer", st.Enabled)
			}
			if err := ValidateForcedBackend(ModeITerm2, st.Enabled); err == nil {
				t.Fatalf("ValidateForcedBackend(iterm2, %v) = nil, want error", st.Enabled)
			}
		})
	}
}
