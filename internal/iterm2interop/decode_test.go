package iterm2interop

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func testPNG(t *testing.T) (*image.RGBA, []byte, string) {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	src.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	src.SetRGBA(1, 0, color.RGBA{G: 255, A: 255})
	src.SetRGBA(0, 1, color.RGBA{B: 255, A: 255})
	src.SetRGBA(1, 1, color.RGBA{R: 255, G: 255, B: 255, A: 255})

	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatalf("encode test PNG: %v", err)
	}
	raw := buf.Bytes()
	return src, raw, base64.StdEncoding.EncodeToString(raw)
}

func TestDecodeValidation(t *testing.T) {
	src, pngRaw, pngB64 := testPNG(t)

	t.Run("valid ST terminator", func(t *testing.T) {
		stream := []byte("\x1b]0;ignored title\x1b\\\x1b]1337;File=inline=1;width=auto;height=16px:" + pngB64 + "\x1b\\")
		term, err := Decode(stream)
		if err != nil {
			t.Fatalf("Decode(valid ST) error = %v", err)
		}
		if len(term.Placements) != 1 || term.Visible != &term.Placements[0] {
			t.Fatalf("placements = %d, visible = %v, want 1 visible placement", len(term.Placements), term.Visible != nil)
		}
		p := term.Placements[0]
		if p.Terminator != "\x1b\\" {
			t.Errorf("Terminator = %q, want %q", p.Terminator, "\x1b\\")
		}
		if p.Format != "png" || !p.Inline || !p.PreserveAspectRatio || p.DeclaredSize != -1 {
			t.Errorf("metadata = (format=%q inline=%v preserve=%v size=%d), want (format=\"png\" inline=true preserve=true size=-1)",
				p.Format, p.Inline, p.PreserveAspectRatio, p.DeclaredSize)
		}
		if p.Row != 1 || p.Col != 1 || p.Cols != 0 || p.Rows != 0 {
			t.Errorf("geometry = (row=%d col=%d cols=%d rows=%d), want (1 1 0 0)",
				p.Row, p.Col, p.Cols, p.Rows)
		}
		if p.Width != 2 || p.Height != 2 || !bytes.Equal(p.Payload, pngRaw) || !bytes.Equal(p.Image.Pix, src.Pix) {
			t.Errorf("decoded image mismatch: got %dx%d (%d raw bytes)", p.Width, p.Height, len(p.Payload))
		}
	})

	rejectCases := []struct {
		name   string
		stream string
	}{
		{
			name:   "missing inline=1",
			stream: "\x1b]1337;File=width=10:" + pngB64 + "\x07",
		},
		{
			name:   "inline=0",
			stream: "\x1b]1337;File=inline=0:" + pngB64 + "\x07",
		},
		{
			name:   "mismatched size",
			stream: fmt.Sprintf("\x1b]1337;File=inline=1;size=%d:%s\x07", len(pngRaw)+1, pngB64),
		},
		{
			name:   "duplicate parameter key",
			stream: "\x1b]1337;File=inline=1;inline=1:" + pngB64 + "\x07",
		},
		{
			name:   "empty parameter field",
			stream: "\x1b]1337;File=inline=1;:" + pngB64 + "\x07",
		},
		{
			name:   "non-strict base64 padding bits",
			stream: "\x1b]1337;File=inline=1:QR==\x07",
		},
		{
			name:   "base64 with embedded newline",
			stream: "\x1b]1337;File=inline=1:" + pngB64[:4] + "\n" + pngB64[4:] + "\x07",
		},
		{
			name:   "corrupt base64",
			stream: "\x1b]1337;File=inline=1:not*base64!\x07",
		},
		{
			name:   "empty payload",
			stream: "\x1b]1337;File=inline=1;size=0:\x07",
		},
		{
			name:   "unsupported image format",
			stream: "\x1b]1337;File=inline=1:" + base64.StdEncoding.EncodeToString([]byte("GIF89a")) + "\x07",
		},
		{
			name:   "corrupt PNG payload",
			stream: "\x1b]1337;File=inline=1:" + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\ncorrupt")) + "\x07",
		},
		{
			name:   "bare ESC inside OSC",
			stream: "\x1b]1337;File=inline=1:\x1b[0m" + pngB64 + "\x07",
		},
		{
			name:   "unterminated OSC",
			stream: "\x1b]1337;File=inline=1:" + pngB64,
		},
		{
			name:   "unterminated CSI",
			stream: "\x1b[25;1",
		},
		{
			name:   "standalone ESC",
			stream: "\x1bX",
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode([]byte(tc.stream)); err == nil {
				t.Fatalf("Decode(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestDecodeTextColumns(t *testing.T) {
	stream := []byte(
		"abcdef\rXY" +
			"\x1b[2;5Habc\x1b[2;6HZ\x1b[2;2HX" +
			"\x1b[3;1H←★🅸\x1b[3;2H!" +
			"\x1b[4;1Hhello\x1b[4;1HXY\x1b[4;1f",
	)
	term, err := Decode(stream)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	wantRows := map[int]string{
		1: "XYcdef",
		2: " X  aZc",
		3: "←!🅸",
		4: "XYllo",
	}
	if len(term.TextRows) != len(wantRows) {
		t.Fatalf("TextRows = %#v, want %#v", term.TextRows, wantRows)
	}
	for row, want := range wantRows {
		if got := term.TextRows[row]; got != want {
			t.Errorf("TextRows[%d] = %q, want %q", row, got, want)
		}
	}
}

func TestDecodeBareEraseDisplayDoesNotClearScreen(t *testing.T) {
	_, _, pngB64 := testPNG(t)
	stream := []byte(
		"keep" +
			"\x1b[2;1H\x1b]1337;File=inline=1:" + pngB64 + "\x07" +
			"\x1b[3;1H\x1b[J",
	)
	term, err := Decode(stream)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if term.Clears != 0 {
		t.Errorf("Clears = %d, want 0", term.Clears)
	}
	if term.Visible == nil {
		t.Errorf("Visible = nil, want placement preserved")
	}
	if got := term.TextRows[1]; got != "keep" {
		t.Errorf("TextRows[1] = %q, want %q", got, "keep")
	}

	cleared, err := Decode(append(stream, "\x1b[2J"...))
	if err != nil {
		t.Fatalf("Decode(with CSI 2J) error = %v", err)
	}
	if cleared.Clears != 1 || cleared.Visible != nil || len(cleared.TextRows) != 0 {
		t.Errorf("after CSI 2J: clears=%d visible=%v textRows=%v, want clears=1 visible=nil textRows=empty",
			cleared.Clears, cleared.Visible != nil, cleared.TextRows)
	}
}

func TestDecodeActivePlacementReplacement(t *testing.T) {
	_, _, pngB64 := testPNG(t)
	place := func(row, col int, dims string) string {
		return fmt.Sprintf("\x1b[%d;%dH\x1b]1337;File=inline=1;%s:%s\x07", row, col, dims, pngB64)
	}

	// A smaller placement does not cover the earlier rectangle, so both remain active.
	nonCovering := place(2, 2, "width=10;height=5") + place(2, 2, "width=8;height=5")
	term, err := Decode([]byte(nonCovering))
	if err != nil {
		t.Fatalf("Decode(non-covering) error = %v", err)
	}
	if len(term.Active) != 2 {
		t.Fatalf("non-covering Active len = %d, want 2", len(term.Active))
	}
	if term.Active[0].Cols != 10 || term.Active[1].Cols != 8 {
		t.Errorf("non-covering Active cols = (%d, %d), want (10, 8)", term.Active[0].Cols, term.Active[1].Cols)
	}
	if term.Visible != &term.Placements[1] {
		t.Errorf("non-covering Visible does not point to latest placement")
	}

	// A larger placement covering both prior rectangles replaces them.
	covering := nonCovering + place(1, 1, "width=12;height=7")
	term, err = Decode([]byte(covering))
	if err != nil {
		t.Fatalf("Decode(covering) error = %v", err)
	}
	if len(term.Active) != 1 {
		t.Fatalf("covering Active len = %d, want 1", len(term.Active))
	}
	if term.Active[0].Row != 1 || term.Active[0].Col != 1 || term.Active[0].Cols != 12 || term.Active[0].Rows != 7 {
		t.Errorf("covering Active[0] = (%d,%d %dx%d), want (1,1 12x7)",
			term.Active[0].Row, term.Active[0].Col, term.Active[0].Cols, term.Active[0].Rows)
	}
	if term.Visible != &term.Placements[2] {
		t.Errorf("covering Visible does not point to covering placement")
	}

	// Unspecified cell dimensions cannot prove coverage, but CSI 2J clears prior placements.
	unsized := covering + place(1, 1, "width=auto;height=auto")
	term, err = Decode([]byte(unsized))
	if err != nil {
		t.Fatalf("Decode(unsized) error = %v", err)
	}
	if len(term.Active) != 2 {
		t.Fatalf("unsized Active len = %d, want 2", len(term.Active))
	}

	cleared := unsized + "\x1b[2J" + place(1, 1, "width=4;height=2")
	term, err = Decode([]byte(cleared))
	if err != nil {
		t.Fatalf("Decode(cleared) error = %v", err)
	}
	if len(term.Active) != 1 || term.Active[0].Cols != 4 || term.Active[0].Rows != 2 {
		t.Fatalf("cleared Active = %d placements, want 1 of size 4x2", len(term.Active))
	}
	if term.Visible != &term.Placements[4] {
		t.Errorf("cleared Visible does not point to post-clear placement")
	}
}
