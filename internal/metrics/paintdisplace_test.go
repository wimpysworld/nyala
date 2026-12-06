package metrics

import (
	"image"
	"math"
	"testing"
)

const paintEps = 1e-9

// paintCellW and paintCellH are the device cell size the paint tests use, matching
// the deterministic headless 8x16 capture. With CellW 8, the device scale is 1, so a
// device pixel is a CSS pixel and box coordinates place directly on the bitmap.
const (
	paintCellW = 8
	paintCellH = 16
)

// newPaintImage returns a white RGBA image of the given device size.
func newPaintImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
		img.Pix[i+1] = 255
		img.Pix[i+2] = 255
		img.Pix[i+3] = 255
	}
	return img
}

// paintGlyphBlock paints a solid dark block at device rectangle [x0,x1) x [y0,y1),
// standing in for a run's leftmost painted glyph ink.
func paintGlyphBlock(img *image.RGBA, x0, y0, x1, y1 int, c PaintColour) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			off := img.PixOffset(x, y)
			img.Pix[off] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = 255
		}
	}
}

// TestPaintDisplacementOffsets checks aligned runs and horizontal or vertical
// shifts within the nearest-first scan window report their signed cell offsets
// without skipping the run.
func TestPaintDisplacementOffsets(t *testing.T) {
	dark := PaintColour{R: 51, G: 51, B: 51}
	cases := []struct {
		name       string
		w, h       int
		inkX, inkY int
		wantH      float64
		wantV      float64
	}{
		{"aligned", 120, 80, 24, 48, 0, 0},
		{"horizontal shift +2", 120, 80, 40, 48, 2, 0},
		{"vertical shift +1", 120, 96, 24, 64, 0, 1},
		{"vertical drift +3", 120, 128, 24, 96, 0, 3},
		{"left drift -1", 120, 80, 16, 48, -1, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img := newPaintImage(tc.w, tc.h)
			paintGlyphBlock(img, tc.inkX, tc.inkY, tc.inkX+6, tc.inkY+8, dark)
			runs := []PaintRun{
				{Text: "hi", Col: 3, Row: 3, FG: dark, X: 24, Y: 48, W: 16, H: 16, CellW: paintCellW},
			}
			got := PaintDisplacement(img, runs, paintCellW, paintCellH)
			if got.Measured != 1 {
				t.Fatalf("Measured = %d, want 1", got.Measured)
			}
			if got.SkippedFraction != 0 {
				t.Errorf("SkippedFraction = %v, want 0", got.SkippedFraction)
			}
			if len(got.PerRun) != 1 || got.PerRun[0].H != tc.wantH || got.PerRun[0].V != tc.wantV {
				t.Errorf("PerRun = %+v, want H %v V %v", got.PerRun, tc.wantH, tc.wantV)
			}
			if math.Abs(got.MeanAbsH-math.Abs(tc.wantH)) > paintEps || math.Abs(got.MaxAbsH-math.Abs(tc.wantH)) > paintEps {
				t.Errorf("horizontal abs = mean %v max %v, want %v", got.MeanAbsH, got.MaxAbsH, math.Abs(tc.wantH))
			}
			if math.Abs(got.MeanAbsV-math.Abs(tc.wantV)) > paintEps || math.Abs(got.MaxAbsV-math.Abs(tc.wantV)) > paintEps {
				t.Errorf("vertical abs = mean %v max %v, want %v", got.MeanAbsV, got.MaxAbsV, math.Abs(tc.wantV))
			}
		})
	}
}

// TestPaintDisplacementSkips checks unmeasurable runs (wide script, ink outside
// the bounded scan window, and low-contrast ink) are skipped and counted toward
// SkippedFraction instead of scoring a false displacement.
func TestPaintDisplacementSkips(t *testing.T) {
	dark := PaintColour{R: 51, G: 51, B: 51}
	faint := PaintColour{R: 250, G: 250, B: 250}
	cases := []struct {
		name     string
		imgW     int
		paintInk bool
		inkX     int
		fg       PaintColour
		text     string
		runW     float64
	}{
		{"wide script", 120, false, 0, dark, "世界", 32},
		{"unreadable ink outside window", 200, true, 160, dark, "hi", 16},
		{"low contrast", 120, true, 24, faint, "hi", 16},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img := newPaintImage(tc.imgW, 80)
			if tc.paintInk {
				paintGlyphBlock(img, tc.inkX, 48, tc.inkX+6, 56, tc.fg)
			}
			runs := []PaintRun{
				{Text: tc.text, Col: 3, Row: 3, FG: tc.fg, X: 24, Y: 48, W: tc.runW, H: 16, CellW: paintCellW},
			}
			got := PaintDisplacement(img, runs, paintCellW, paintCellH)
			if got.Measured != 0 {
				t.Errorf("Measured = %d, want 0", got.Measured)
			}
			if got.Skipped != 1 || got.SkippedFraction != 1 {
				t.Errorf("Skipped = %d frac %v, want 1 and 1", got.Skipped, got.SkippedFraction)
			}
		})
	}
}

// TestPaintDisplacementLeftNeighbour checks nearest-first does not mistake a
// left-neighbour's ink for the run's own start. A neighbour glyph paints one cell left
// of the box (col 2); the run's own ink sits at its box col 3. The scan sweeps columns
// nearest first from the box origin, so it finds the run's own ink at col 3 (offset 0)
// before the neighbour at col 2, and reports zero displacement.
func TestPaintDisplacementLeftNeighbour(t *testing.T) {
	img := newPaintImage(120, 80)
	dark := PaintColour{R: 51, G: 51, B: 51}
	// Neighbour ink one cell left (col 2).
	paintGlyphBlock(img, 16, 48, 22, 56, dark)
	// The run's own ink at its box col 3.
	paintGlyphBlock(img, 24, 48, 30, 56, dark)
	runs := []PaintRun{
		{Text: "hi", Col: 3, Row: 3, FG: dark, X: 24, Y: 48, W: 16, H: 16, CellW: paintCellW},
	}
	got := PaintDisplacement(img, runs, paintCellW, paintCellH)
	if got.Measured != 1 {
		t.Fatalf("Measured = %d, want 1", got.Measured)
	}
	if got.PerRun[0].H != 0 {
		t.Errorf("PerRun H = %v, want 0 (nearest-first finds the run's own ink at the box origin)", got.PerRun[0].H)
	}
}

// TestPaintDisplacementNilAndEmpty checks the guards: a nil image, a non-positive
// cell, and no runs each return the zero value.
func TestPaintDisplacementNilAndEmpty(t *testing.T) {
	runs := []PaintRun{{Text: "hi", Col: 0, Row: 0, X: 0, Y: 0, W: 8, H: 16, CellW: paintCellW}}
	if got := PaintDisplacement(nil, runs, paintCellW, paintCellH); got.Measured != 0 || got.Skipped != 0 {
		t.Errorf("nil image = %+v, want zero", got)
	}
	img := newPaintImage(40, 40)
	if got := PaintDisplacement(img, runs, 0, paintCellH); got.Measured != 0 {
		t.Errorf("zero cell width = %+v, want zero", got)
	}
	if got := PaintDisplacement(img, nil, paintCellW, paintCellH); got.Measured != 0 {
		t.Errorf("no runs = %+v, want zero", got)
	}
}
