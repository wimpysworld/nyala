package block

import (
	"image"
	"image/color"
	"io"
	"testing"

	"github.com/wimpysworld/nyala/internal/render"
	"github.com/wimpysworld/nyala/internal/rowband"
)

// bpSize is one grid geometry, cols x rows terminal cells. The block source
// bitmap the compose samples is not cols*16 x rows*33: the engine downsamples the
// screencast to the sub-cell footprint before compose, so the source extent is
// render.BlockCaptureSize (cols*2 x rows*4 quadrant, cols*2 x rows*3 sextant). The
// 16x33 terminal cell sizes only the graphics backends, not the block path.
type bpSize struct {
	name       string
	cols, rows int
}

// bpSizes is the two measured geometries: a 120x40 grid (4,800 cells) and a
// 240x86 grid (20,640 cells), both at the terminal's 16x33 cell.
var bpSizes = []bpSize{
	{"120x40", 120, 40},
	{"240x86", 240, 86},
}

// BenchmarkBlockCompose measures the downsample + two-colour pick + binarise over
// a full grid with no overlay, for every scheme and both sizes. It reuses the
// benchImage worst case (every cell non-flat) and the ComposeInto reused-grid path
// the live viewer drives.
func BenchmarkBlockCompose(b *testing.B) {
	for _, scheme := range []struct {
		name string
		s    Scheme
		rs   render.BlockScheme
	}{
		{"quadrant", SchemeQuadrant, render.BlockQuadrant},
		{"sextant", SchemeSextant, render.BlockSextant},
	} {
		b.Run(scheme.name, func(b *testing.B) {
			for _, sz := range bpSizes {
				b.Run(sz.name, func(b *testing.B) {
					br := Renderer{Cols: sz.cols, Rows: sz.rows, Scheme: scheme.s}
					pxW, pxH := render.BlockCaptureSize(scheme.rs, sz.cols, sz.rows)
					f := render.Frame{Img: benchImage(pxW, pxH)}
					var dst Grid
					br.ComposeInto(&dst, f)
					b.ReportAllocs()
					for b.Loop() {
						br.ComposeInto(&dst, f)
					}
				})
			}
		})
	}
}

// BenchmarkBlockComposeParallel measures the same compose worst case as
// BenchmarkBlockCompose, but split across a rowband.Pool by grid-row bands, for
// every scheme and both sizes. It reuses one pool and one ParallelCompose driver
// built outside the timed loop, so it times the per-frame fan-out, not the pool
// build, and pairs with BenchmarkBlockCompose to report the parallel speedup.
func BenchmarkBlockComposeParallel(b *testing.B) {
	pool := rowband.New()
	defer pool.Close()
	pc := NewParallelCompose()
	for _, scheme := range []struct {
		name string
		s    Scheme
		rs   render.BlockScheme
	}{
		{"quadrant", SchemeQuadrant, render.BlockQuadrant},
		{"sextant", SchemeSextant, render.BlockSextant},
	} {
		b.Run(scheme.name, func(b *testing.B) {
			for _, sz := range bpSizes {
				b.Run(sz.name, func(b *testing.B) {
					br := Renderer{Cols: sz.cols, Rows: sz.rows, Scheme: scheme.s}
					pxW, pxH := render.BlockCaptureSize(scheme.rs, sz.cols, sz.rows)
					f := render.Frame{Img: benchImage(pxW, pxH)}
					var dst Grid
					pc.ComposeInto(&br, &dst, f, pool)
					b.ReportAllocs()
					for b.Loop() {
						pc.ComposeInto(&br, &dst, f, pool)
					}
				})
			}
		})
	}
}

var (
	benchColourFG, benchColourBG color.RGBA
	benchQuadrantSample          [4]color.RGBA
)

// BenchmarkMaskColours isolates the mask-keyed foreground/background averaging
// used after quadrant and sextant luma selection.
func BenchmarkMaskColours(b *testing.B) {
	cs := [6]color.RGBA{
		{R: 1, G: 254, B: 63, A: 0xff},
		{R: 255, G: 2, B: 191, A: 0xff},
		{R: 17, G: 99, B: 240, A: 0xff},
		{R: 203, G: 71, B: 5, A: 0xff},
		{R: 88, G: 144, B: 222, A: 0xff},
		{R: 250, G: 31, B: 127, A: 0xff},
	}
	b.Run("quadrant", func(b *testing.B) {
		mask := 0
		var fg, bg color.RGBA
		b.ReportAllocs()
		for b.Loop() {
			mask = mask%14 + 1
			fg, bg = quadrantColours(mask, cs[0], cs[1], cs[2], cs[3])
		}
		benchColourFG, benchColourBG = fg, bg
	})
	b.Run("sextant", func(b *testing.B) {
		mask := 0
		var fg, bg color.RGBA
		b.ReportAllocs()
		for b.Loop() {
			mask = mask%62 + 1
			fg, bg = sextantColours(mask, cs[0], cs[1], cs[2], cs[3], cs[4], cs[5])
		}
		benchColourFG, benchColourBG = fg, bg
	})
}

// BenchmarkQuadrantSampling isolates the exact-size source reads and vertical
// two-pixel averages that produce one cell's four quadrant colours.
func BenchmarkQuadrantSampling(b *testing.B) {
	const cols, rows = 240, 86
	img := benchImage(cols*cellPxW, rows*cellPxH)
	cell := 0
	var x, y, z, w color.RGBA
	b.ReportAllocs()
	for b.Loop() {
		col, row := cell%cols, cell/cols
		x, y, z, w = sampleQuadrantExact(img, col, row)
		cell++
		if cell == cols*rows {
			cell = 0
		}
	}
	benchQuadrantSample = [4]color.RGBA{x, y, z, w}
}

// BenchmarkBlockDiff drives the differ over a full-motion grid (every cell changes
// each pass) in truecolour, for both sizes. It is the worst-case live paint: no
// cell coalesces, so every cell rebuilds its SGR and glyph and writes.
func BenchmarkBlockDiff(b *testing.B) {
	for _, sz := range bpSizes {
		b.Run(sz.name, func(b *testing.B) {
			frames := [2]Grid{
				motionGrid(sz.cols, sz.rows, 0),
				motionGrid(sz.cols, sz.rows, 1),
			}
			var d GridDiff
			if err := d.EmitTrueColour(io.Discard, frames[0]); err != nil { // seed prev
				b.Fatal(err)
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				if err := d.EmitTrueColour(io.Discard, frames[i&1]); err != nil {
					b.Fatal(err)
				}
				i++
			}
		})
	}
}

// BenchmarkBlockOverlay isolates the overlay fold: a pristine composed grid is
// copied into a work grid each pass (a Cells memmove), then the runs fold on. It
// measures applyOverlay alone (grapheme segmentation, cell claiming, cellBGAverageFrom,
// boundary recompose), not the downsample, for both sizes. Runs carry cached
// DisplayCells, the engine's decode-time shape.
func BenchmarkBlockOverlay(b *testing.B) {
	for _, sz := range bpSizes {
		b.Run(sz.name, func(b *testing.B) {
			br := Renderer{Cols: sz.cols, Rows: sz.rows, Scheme: SchemeQuadrant}
			pxW, pxH := render.BlockCaptureSize(render.BlockQuadrant, sz.cols, sz.rows)
			img := benchImage(pxW, pxH)
			pristine := br.Compose(render.Frame{Img: img})
			f := render.Frame{Img: img, Text: benchRuns(sz.rows)}
			work := Grid{Cols: sz.cols, Rows: sz.rows, Cells: make([]Cell, len(pristine.Cells))}
			b.ReportAllocs()
			for b.Loop() {
				copy(work.Cells, pristine.Cells)
				applyOverlay(&work, f, SchemeQuadrant)
			}
		})
	}
}

// benchImage builds a pxW x pxH RGBA image whose pixels vary within every
// scheme sub-cell block, so each cell binarises to a non-flat mask (neither all
// dark nor all bright). That is the worst case for the compose colour sums: the
// flat-cell fast path never fires, so every cell runs the bright/dark split.
func benchImage(pxW, pxH int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, pxW, pxH))
	for y := range pxH {
		for x := range pxW {
			// A checkerboard of dark and bright pixels within each block splits the
			// luma every cell, and a slow colour drift keeps the averaged colours
			// distinct rather than a single flat value.
			v := byte(((x*7 + y*13) & 0x3f) + 64)
			if (x+y)&1 == 0 {
				v = byte(((x*5 + y*11) & 0x1f) + 192)
			}
			i := img.PixOffset(x, y)
			img.Pix[i] = v
			img.Pix[i+1] = v ^ 0x33
			img.Pix[i+2] = v + 19
			img.Pix[i+3] = 0xff
		}
	}
	return img
}

// benchRuns builds one overlay run per row that carries box geometry, CellW,
// and cached DisplayCells, so the compose boundary recompose runs and the
// sub-cell background average fires. The runs are short words at a fractional
// box offset, the shape the engine decode produces.
func benchRuns(rows int) []render.GlyphRun {
	const cellCSSW = 8.0
	runs := make([]render.GlyphRun, 0, rows)
	for row := range rows {
		text := "example words on a line to compose"
		col := 1
		w := float64(len(text)) * cellCSSW
		run := render.GlyphRun{
			Col:          col,
			Row:          row,
			Text:         text,
			FG:           color.RGBA{R: 220, G: 220, B: 220, A: 0xff},
			X:            float64(col)*cellCSSW + 3, // fractional offset so the recompose has residue
			Y:            float64(row) * 16,
			W:            w,
			H:            16,
			CellW:        cellCSSW,
			DisplayCells: render.DisplayWidth(text),
		}
		runs = append(runs, run)
	}
	return runs
}

// motionGrid builds a cols x rows grid whose every cell carries a distinct
// glyph colour, shifted by phase, so consecutive frames change every cell. It is
// the worst case for the differ: a full-motion scroll where no cell coalesces.
func motionGrid(cols, rows, phase int) Grid {
	g := Grid{Cols: cols, Rows: rows, Cells: make([]Cell, cols*rows)}
	for row := range rows {
		for col := range cols {
			v := byte((col + row + phase) * 7 & 0xff)
			g.Cells[row*cols+col] = Cell{
				Glyph: 0x2588,
				FG:    color.RGBA{R: v, G: v ^ 0x55, B: v + 17, A: 0xff},
				BG:    color.RGBA{R: v + 3, G: v, B: v ^ 0x22, A: 0xff},
			}
		}
	}
	return g
}
