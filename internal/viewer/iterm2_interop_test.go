//go:build iterm2interop

package viewer

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/wimpysworld/nyala/internal/iterm2interop"
	"github.com/wimpysworld/nyala/internal/metrics"
	"github.com/wimpysworld/nyala/internal/render"
)

// TestITerm2TerminalRoundTrip drives the production live viewer assembly path
// for BackendITerm2 across PNG and JPEG q90 frames, decodes the concatenated
// terminal byte stream with the independent OSC 1337 terminal model, and checks
// framing, cursor re-anchoring, exact payload identity, decoded pixels, image
// replacement, and bottom bar preservation.
func TestITerm2TerminalRoundTrip(t *testing.T) {
	const (
		cols     = 80
		rows     = 25
		wantRows = 24
	)
	if got := engineRows(rows); got != wantRows {
		t.Fatalf("engineRows(%d) = %d, want %d", rows, got, wantRows)
	}

	st := NewState(cols, rows)
	st.Backend = BackendITerm2
	session := &streamSession{
		st:        &st,
		launchURL: "https://example.com",
	}

	firstPNGImg := iterm2InteropNoiseFixture(64, 48, 1)
	secondJPEGImg := iterm2InteropGradientBlockFixture()
	thirdPNGImg := iterm2InteropNoiseFixture(160, 120, 3)

	firstPNG := encodeITerm2InteropPNG(t, firstPNGImg)
	secondJPEG := encodeITerm2InteropJPEG(t, secondJPEGImg)
	thirdPNG := encodeITerm2InteropPNG(t, thirdPNGImg)
	wantDecodedJPEG := decodeITerm2InteropJPEG(t, secondJPEG)

	cases := []struct {
		name      string
		format    string
		raw       []byte
		wantImage *image.RGBA
		preJPEG   *image.RGBA
	}{
		{
			name:      "frame 1 PNG",
			format:    "png",
			raw:       firstPNG,
			wantImage: firstPNGImg,
		},
		{
			name:      "frame 2 JPEG q90",
			format:    "jpeg",
			raw:       secondJPEG,
			wantImage: wantDecodedJPEG,
			preJPEG:   secondJPEGImg,
		},
		{
			name:      "frame 3 PNG",
			format:    "png",
			raw:       thirdPNG,
			wantImage: thirdPNGImg,
		},
	}

	var stream bytes.Buffer
	var frameBuf bytes.Buffer
	for _, tc := range cases {
		frame := render.Frame{
			EncodedPNG: base64.StdEncoding.EncodeToString(tc.raw),
		}
		if _, err := session.assemble(&frameBuf, frame); err != nil {
			t.Fatalf("%s assemble: %v", tc.name, err)
		}
		stream.Write(frameBuf.Bytes())
	}

	terminal, err := iterm2interop.Decode(stream.Bytes())
	if err != nil {
		t.Fatalf("iterm2interop.Decode: %v", err)
	}
	if terminal.Clears != 1 {
		t.Fatalf("terminal.Clears = %d, want 1", terminal.Clears)
	}
	if len(terminal.Placements) != len(cases) {
		t.Fatalf("decoded %d placements, want %d", len(terminal.Placements), len(cases))
	}

	for i, tc := range cases {
		placement := terminal.Placements[i]
		if placement.Row != 1 || placement.Col != 1 {
			t.Fatalf("%s landed at (%d,%d), want (1,1)", tc.name, placement.Row, placement.Col)
		}
		if placement.Cols != cols || placement.Rows != wantRows {
			t.Fatalf("%s cell size = %dx%d, want %dx%d", tc.name, placement.Cols, placement.Rows, cols, wantRows)
		}
		if !placement.Inline {
			t.Fatalf("%s Inline = false, want true", tc.name)
		}
		if placement.PreserveAspectRatio {
			t.Fatalf("%s PreserveAspectRatio = true, want false", tc.name)
		}
		if placement.DeclaredSize != len(tc.raw) {
			t.Fatalf("%s DeclaredSize = %d, want %d", tc.name, placement.DeclaredSize, len(tc.raw))
		}
		if placement.Terminator != "\x07" {
			t.Fatalf("%s Terminator = %q, want BEL", tc.name, placement.Terminator)
		}
		if placement.Format != tc.format {
			t.Fatalf("%s Format = %q, want %q", tc.name, placement.Format, tc.format)
		}
		if !bytes.Equal(placement.Payload, tc.raw) {
			t.Fatalf("%s decoded payload differs from input raw bytes", tc.name)
		}
		if placement.Width != tc.wantImage.Bounds().Dx() || placement.Height != tc.wantImage.Bounds().Dy() {
			t.Fatalf("%s dimensions = %dx%d, want %dx%d", tc.name, placement.Width, placement.Height, tc.wantImage.Bounds().Dx(), tc.wantImage.Bounds().Dy())
		}
		assertITerm2InteropImage(t, placement.Image, tc.wantImage)

		if tc.preJPEG != nil {
			score := metrics.ScorePair(placement.Image, tc.preJPEG)
			if score.PSNR < 30.0 || score.SSIM < 0.95 {
				t.Fatalf("%s quality vs pre-compression source: PSNR=%.2f dB SSIM=%.4f, want PSNR>=30.0 SSIM>=0.95",
					tc.name, score.PSNR, score.SSIM)
			}
		}
	}

	if len(terminal.Active) != 1 {
		t.Fatalf("len(terminal.Active) = %d, want 1", len(terminal.Active))
	}
	assertITerm2InteropImage(t, terminal.Active[0].Image, thirdPNGImg)
	if terminal.Visible == nil {
		t.Fatal("terminal.Visible is nil, want final placement")
	}
	assertITerm2InteropImage(t, terminal.Visible.Image, thirdPNGImg)

	if terminal.CursorRow != rows {
		t.Fatalf("terminal.CursorRow = %d, want %d", terminal.CursorRow, rows)
	}
	barRow := terminal.TextRows[rows]
	if !strings.Contains(barRow, "example.com") {
		t.Fatalf("row %d text %q missing URL example.com", rows, barRow)
	}
	if !strings.Contains(barRow, barGlyphITerm2) {
		t.Fatalf("row %d text %q missing iTerm2 bar glyph %q", rows, barRow, barGlyphITerm2)
	}
}

func iterm2InteropNoiseFixture(width, height int, seed uint32) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	state := seed
	for i := 0; i < len(img.Pix); i += 4 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		binary.LittleEndian.PutUint32(img.Pix[i:i+4], state)
		img.Pix[i+3] = 0xff
	}
	return img
}

func iterm2InteropGradientBlockFixture() *image.RGBA {
	const width, height = 128, 96
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			r := uint8((x * 255) / (width - 1))
			g := uint8((y * 255) / (height - 1))
			b := uint8(((x + y) * 255) / (width + height - 2))
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 0xff})
		}
	}
	blocks := []struct {
		rect image.Rectangle
		fill color.RGBA
	}{
		{rect: image.Rect(16, 16, 48, 48), fill: color.RGBA{R: 220, G: 50, B: 47, A: 0xff}},
		{rect: image.Rect(64, 24, 112, 56), fill: color.RGBA{R: 38, G: 139, B: 210, A: 0xff}},
		{rect: image.Rect(32, 60, 96, 84), fill: color.RGBA{R: 133, G: 153, B: 0, A: 0xff}},
	}
	for _, blk := range blocks {
		draw.Draw(img, blk.rect, &image.Uniform{C: blk.fill}, image.Point{}, draw.Src)
	}
	return img
}

func encodeITerm2InteropPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatalf("encode PNG fixture: %v", err)
	}
	return out.Bytes()
}

func encodeITerm2InteropJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode JPEG fixture: %v", err)
	}
	return out.Bytes()
}

func decodeITerm2InteropJPEG(t *testing.T, raw []byte) *image.RGBA {
	t.Helper()
	decoded, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode JPEG fixture: %v", err)
	}
	bounds := decoded.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(out, out.Bounds(), decoded, bounds.Min, draw.Src)
	return out
}

func assertITerm2InteropImage(t *testing.T, got, want *image.RGBA) {
	t.Helper()
	if got == nil {
		t.Fatal("decoded image is nil")
	}
	if !got.Bounds().Eq(want.Bounds()) {
		t.Fatalf("decoded bounds = %v, want %v", got.Bounds(), want.Bounds())
	}
	for y := range want.Bounds().Dy() {
		for x := range want.Bounds().Dx() {
			gotPixel, wantPixel := got.RGBAAt(x, y), want.RGBAAt(x, y)
			if gotPixel != wantPixel {
				t.Fatalf("pixel (%d,%d) = %#v, want %#v", x, y, gotPixel, wantPixel)
			}
		}
	}
}
