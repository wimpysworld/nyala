package engine

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"
)

// layoutScaleEps is the tolerance for the fractional layout-scale compare. The
// image-maths note bars exact float equality; a small epsilon absorbs the residue.
const layoutScaleEps = 1e-9

// TestBlockLayoutScale pins the block-backend cell-density normalisation,
// mirroring the graphics pins: Z = cellW/blockCellCSSW in the common case, so
// it is a per-terminal constant, integer on the common cells, and stable
// across resizes.
func TestBlockLayoutScale(t *testing.T) {
	cases := []struct {
		name  string
		cols  int
		cellW int
		want  float64
	}{
		// A 16 px cell doubles the 8 px density anchor: 158*16 = 2528 surface over
		// the 1264 target gives Z = 2, the interop reference geometry.
		{"cell 16 scales to 2", 158, 16, 2},
		// An 8 px cell matches the anchor exactly: surface equals target, Z = 1.
		{"cell 8 holds at 1", 240, 8, 1},
		// 120 cols * 8 = 960 surface sits under the 1024 floor target, so the
		// surface guard wins: cssW = 960, Z = 1, never a sub-1 shrink.
		{"sub-floor surface guard holds at 1", 120, 8, 1},
		// The floor engages on a narrow grid with big cells: 100*8 = 800 target
		// lifts to 1024, so the 1600 surface gives Z = 1600/1024 = 1.5625.
		{"floor lifts a narrow grid", 100, 16, 1.5625},
		// Ghostty's device-pixel cell 26 over the 8 px anchor: 156*26 = 4056
		// surface over the 1248 target gives Z = 3.25.
		{"Ghostty cell 26 scales to 3.25", 156, 26, 3.25},
		// A degenerate grid falls back to 1 rather than dividing by zero.
		{"degenerate grid falls back to 1", 0, 8, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := blockLayoutScale(c.cols, c.cellW)
			if math.Abs(got-c.want) > layoutScaleEps {
				t.Errorf("blockLayoutScale(%d, %d) = %g, want %g", c.cols, c.cellW, got, c.want)
			}
		})
	}
}

// TestGraphicsLayoutScale pins the graphics-backend cell-density normalisation
// across the observed terminal unit split, wide uncapped grids, and the floor
// edge. The reference window is 156 columns.
func TestGraphicsLayoutScale(t *testing.T) {
	cases := []struct {
		name  string
		cols  int
		cellW int
		want  float64
	}{
		// Kitty, Rio, and Contour report logical-point cells (16 px wide at the
		// reference window): the 2496 surface equals the 2496 target, so Z is 1
		// and rendering stays pixel-identical to the pre-normalisation path.
		{"logical-point cell 16 holds at 1", 156, 16, 1},
		// Ghostty and WezTerm report scaled device pixels (26 px wide at the same
		// window): the 4056 surface over the 2496 target gives Z = 1.625, so the
		// page lays out at the same CSS density as the logical-point terminals.
		{"device-pixel cell 26 scales to 1.625", 156, 26, 1.625},
		// A genuinely small cell lays out at the surface, never wider: no shrink.
		{"small cell 8 holds at 1", 156, 8, 1},
		// A very wide grid keeps the per-column density with no ceiling:
		// 250*16 = 4000 surface equals the 4000 target, so Z is 1.
		{"wide logical-point grid holds at 1", 250, 16, 1},
		// A scaled super-ultrawide (device-pixel cell 26 over 250 cols) keeps
		// the exact unit normalisation a ceiling would distort: 6500 surface
		// over the 4000 target gives Z = 1.625.
		{"wide device-pixel grid scales to 1.625", 250, 26, 1.625},
		// A sub-floor surface keeps a desktop layout: the floor wins and Z < 1,
		// the one case where content lays out wider than the device surface.
		{"sub-floor surface takes the floor", 60, 16, 0.9375},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := graphicsLayoutScale(c.cols, c.cellW)
			if math.Abs(got-c.want) > layoutScaleEps {
				t.Errorf("graphicsLayoutScale(%d, %d) = %g, want %g", c.cols, c.cellW, got, c.want)
			}
		})
	}
}

// TestLayoutScaleBackendGate checks the engine method routes each backend to its
// own density anchor: the block backend takes blockLayoutScale (8 CSS px per
// column) and a graphics backend takes graphicsLayoutScale (16 CSS px per
// column). The Ghostty-like geometry (device-pixel cell 26) makes the two
// formulas diverge: Z 3.25 against Z 1.625.
func TestLayoutScaleBackendGate(t *testing.T) {
	const cols, cellW = 156, 26

	block := &ChromiumEngine{backend: backendBlock, cols: cols, cellW: cellW}
	if got, want := block.layoutScale(), 3.25; math.Abs(got-want) > layoutScaleEps {
		t.Errorf("block layoutScale = %g, want %g (block density scale)", got, want)
	}
	for _, backend := range []backend{backendSixel, backendKitty} {
		g := &ChromiumEngine{backend: backend, cols: cols, cellW: cellW}
		if got := g.layoutScale(); math.Abs(got-1.625) > layoutScaleEps {
			t.Errorf("%s layoutScale = %g, want 1.625 (graphics density scale)", backend, got)
		}
	}
}

// encodeBase64JPEG builds a solid red 8x8 image, encodes it as JPEG, and
// base64-encodes it. JPEG decodes to YCbCr, so this exercises an explicit test-only
// RGBA conversion after the native production decode. A solid fill avoids JPEG chroma
// subsampling bleed (which a lone red pixel on a tiny image suffers), so the
// decoded colour stays close to the source. JPEG is lossy, so it is only
// approximately the source.
func encodeBase64JPEG(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	red := color.RGBA{R: 200, G: 10, B: 20, A: 0xff}
	for y := range 8 {
		for x := range 8 {
			img.Set(x, y, red)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatalf("encode test JPEG: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// absDiff returns the absolute difference of two bytes as a byte, for the JPEG
// tolerance compare.
func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}
