package palette

import (
	"image/color"
	"strings"
	"testing"
)

// testPalette returns a palette of n entries whose channels vary per entry, so
// a wrong index or a wrong channel order shows in the emitted bytes.
func testPalette(n int) color.Palette {
	entries := make(color.Palette, n)
	for i := range entries {
		entries[i] = color.RGBA{R: uint8(i), G: uint8(i + 1), B: uint8(i + 2), A: 0xff} //nolint:gosec // Deliberate 8-bit wrap for test data.
	}
	return entries
}

// TestAppendOSC4ChunksTheEntries proves the chunked form: N entries need
// ceil(N/MaxOSC4Entries) introducers, each with its own ST terminator, and
// every entry appears exactly once.
func TestAppendOSC4ChunksTheEntries(t *testing.T) {
	for _, n := range []int{1, 2, 7, 8, 16, 240, 256} {
		got := string(AppendOSC4(nil, testPalette(n), 0))
		want := (n + MaxOSC4Entries - 1) / MaxOSC4Entries
		if introducers := strings.Count(got, osc4Introducer); introducers != want {
			t.Errorf("%d entries: got %d introducers, want %d", n, introducers, want)
		}
		if terminators := strings.Count(got, "\x1b\\"); terminators != want {
			t.Errorf("%d entries: got %d terminators, want %d", n, terminators, want)
		}
		if pairs := strings.Count(got, ";rgb:"); pairs != n {
			t.Errorf("%d entries: got %d specs, want %d", n, pairs, n)
		}
	}
}

// TestAppendOSC4SequenceParameterCount proves the reason the emitter chunks at
// all: no sequence carries more than MaxOSC4Entries entries, and every sequence
// carries an odd parameter count no greater than fifteen. The vte parser behind
// Alacritty and Rio truncates at sixteen parameters and then drops a sequence
// whose count is even, so either breach loses the whole palette on those
// terminals. For the production 240-entry palette at base 16, it also proves
// the emitted register range runs from 16 to 255 without emitting 256.
func TestAppendOSC4SequenceParameterCount(t *testing.T) {
	for _, n := range []int{1, 6, 7, 8, 15, 240} {
		payload := string(AppendOSC4(nil, testPalette(n), 16))
		for _, sequence := range splitOSC4(t, payload) {
			params := strings.Count(sequence, ";") + 1
			if entries := strings.Count(sequence, ";rgb:"); entries > MaxOSC4Entries {
				t.Errorf("%d entries: sequence %q carries %d entries, want at most %d", n, sequence, entries, MaxOSC4Entries)
			}
			if params%2 == 0 || params > 15 {
				t.Errorf("%d entries: sequence %q carries %d parameters, want an odd count of at most 15", n, sequence, params)
			}
		}
		if n == 240 && (!strings.HasPrefix(payload, "\x1b]4;16;rgb:") || !strings.HasSuffix(payload, ";255;rgb:ef/f0/f1\x1b\\") || strings.Contains(payload, ";256;")) {
			t.Errorf("240 entries at base 16: want registers 16..255 with no 256, got %q", payload)
		}
	}
}

// splitOSC4 returns the palette-set sequences in payload, terminators dropped,
// and fails the test on a sequence that no ST terminates.
func splitOSC4(t *testing.T, payload string) []string {
	t.Helper()
	var out []string
	for _, part := range strings.Split(payload, osc4Introducer) {
		if part == "" {
			continue
		}
		body, found := strings.CutSuffix(part, "\x1b\\")
		if !found {
			t.Fatalf("sequence %q has no ST terminator", part)
		}
		out = append(out, body)
	}
	return out
}

// TestAppendOSC4Format pins the exact ST-terminated "rgb:RR/GG/BB" byte form
// across index bases, caller buffer prefixes, lowercase hex digits, and short
// final chunks.
func TestAppendOSC4Format(t *testing.T) {
	tests := []struct {
		name    string
		dst     []byte
		entries color.Palette
		base    int
		want    string
	}{
		{
			name: "lowercase-hex-base-16",
			entries: color.Palette{
				color.RGBA{R: 0x00, G: 0x11, B: 0x22, A: 0xff},
				color.RGBA{R: 0xab, G: 0xcd, B: 0xef, A: 0xff},
			},
			base: 16,
			want: "\x1b]4;16;rgb:00/11/22;17;rgb:ab/cd/ef\x1b\\",
		},
		{
			name:    "appends-to-prefix",
			dst:     []byte("prefix"),
			entries: color.Palette{color.RGBA{R: 0x01, G: 0x02, B: 0x03, A: 0xff}},
			base:    0,
			want:    "prefix\x1b]4;0;rgb:01/02/03\x1b\\",
		},
		{
			name:    "base-0",
			entries: testPalette(3),
			base:    0,
			want:    "\x1b]4;0;rgb:00/01/02;1;rgb:01/02/03;2;rgb:02/03/04\x1b\\",
		},
		{
			name:    "base-16",
			entries: testPalette(3),
			base:    16,
			want:    "\x1b]4;16;rgb:00/01/02;17;rgb:01/02/03;18;rgb:02/03/04\x1b\\",
		},
		{
			name:    "base-253",
			entries: testPalette(3),
			base:    253,
			want:    "\x1b]4;253;rgb:00/01/02;254;rgb:01/02/03;255;rgb:02/03/04\x1b\\",
		},
		{
			name:    "short-final-chunk",
			entries: testPalette(9),
			base:    16,
			want: "\x1b]4;16;rgb:00/01/02;17;rgb:01/02/03;18;rgb:02/03/04;19;rgb:03/04/05;20;rgb:04/05/06;21;rgb:05/06/07;22;rgb:06/07/08\x1b\\" +
				"\x1b]4;23;rgb:07/08/09;24;rgb:08/09/0a\x1b\\",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := string(AppendOSC4(test.dst, test.entries, test.base)); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// TestAppendOSC4EmptyPaletteEmitsNothing proves a frame that reuses its palette
// writes no palette bytes, not an empty OSC sequence.
func TestAppendOSC4EmptyPaletteEmitsNothing(t *testing.T) {
	for name, entries := range map[string]color.Palette{"nil": nil, "empty": {}} {
		if got := AppendOSC4(nil, entries, 16); len(got) != 0 {
			t.Errorf("%s palette: got %q, want no bytes", name, got)
		}
		if got := string(AppendOSC4([]byte("prefix"), entries, 16)); got != "prefix" {
			t.Errorf("%s palette: got %q, want the buffer unchanged", name, got)
		}
	}
}

// TestAppendOSC4DoesNotAllocate proves the append form allocates nothing when
// the caller's buffer has the capacity, which is what the frame path relies on.
func TestAppendOSC4DoesNotAllocate(t *testing.T) {
	entries := testPalette(240)
	buffer := make([]byte, 0, len(AppendOSC4(nil, entries, 16)))
	if got := testing.AllocsPerRun(100, func() { _ = AppendOSC4(buffer[:0], entries, 16) }); got != 0 {
		t.Errorf("got %v allocations, want 0", got)
	}
}
