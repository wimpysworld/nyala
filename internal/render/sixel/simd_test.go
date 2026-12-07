package sixel

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

func TestMapYCbCr420PairRowSIMDMatchesScalar(t *testing.T) {
	t.Parallel()
	lut := make([]uint8, 1<<15)
	for i := range lut {
		lut[i] = uint8((i*37 + i>>5 + i>>10) & 0xff) //nolint:gosec // Deterministic hash across all 32768 keys.
	}

	// Exhaustive boundary combinations of (Y, Cb, Cr) around 0, 128, 255 and
	// clipping thresholds.
	vals := []uint8{0, 1, 15, 16, 64, 127, 128, 129, 192, 235, 240, 254, 255}
	n := len(vals)
	totalPairs := n * n * n
	y0 := make([]uint8, totalPairs*2)
	y1 := make([]uint8, totalPairs*2)
	cb := make([]uint8, totalPairs)
	cr := make([]uint8, totalPairs)
	idx := 0
	for _, yv := range vals {
		for _, cbv := range vals {
			for _, crv := range vals {
				cb[idx] = cbv
				cr[idx] = crv
				y0[idx*2] = yv
				y0[idx*2+1] = 255 - yv
				y1[idx*2] = uint8((int(yv) + 73) & 0xff)    //nolint:gosec // Test pattern.
				y1[idx*2+1] = uint8((int(yv) + 191) & 0xff) //nolint:gosec // Test pattern.
				idx++
			}
		}
	}

	got0 := make([]uint8, totalPairs*2)
	got1 := make([]uint8, totalPairs*2)
	want0 := make([]uint8, totalPairs*2)
	want1 := make([]uint8, totalPairs*2)
	mapYCbCr420PairRow(got0, got1, y0, y1, cb, cr, lut, totalPairs)
	mapYCbCr420PairRowScalar(want0, want1, y0, y1, cb, cr, lut, totalPairs)
	if !bytes.Equal(got0, want0) || !bytes.Equal(got1, want1) {
		t.Fatal("boundary YCbCr SIMD mapping differs from scalar")
	}

	// Edge widths including odd/short/unaligned/full-HD pair counts.
	widths := []int{0, 1, 2, 3, 4, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 1920}
	for _, w := range widths {
		pairs := w / 2
		if pairs == 0 {
			continue
		}
		g0 := make([]uint8, pairs*2)
		g1 := make([]uint8, pairs*2)
		w0 := make([]uint8, pairs*2)
		w1 := make([]uint8, pairs*2)
		mapYCbCr420PairRow(g0, g1, y0[:pairs*2], y1[:pairs*2], cb[:pairs], cr[:pairs], lut, pairs)
		mapYCbCr420PairRowScalar(w0, w1, y0[:pairs*2], y1[:pairs*2], cb[:pairs], cr[:pairs], lut, pairs)
		if !bytes.Equal(g0, w0) || !bytes.Equal(g1, w1) {
			t.Fatalf("width=%d (pairs=%d) SIMD mapping differs from scalar", w, pairs)
		}
	}
}

func TestMapPalettedYCbCrEdgeGeometries(t *testing.T) {
	t.Parallel()
	palette := mappingTestPalette()
	lut := serialPaletteLUT(palette)

	rects := []image.Rectangle{
		image.Rect(0, 0, 1, 1),
		image.Rect(0, 0, 7, 5),
		image.Rect(0, 0, 17, 13),
		image.Rect(2, 3, 67, 36),
		image.Rect(3, 5, 34, 20),
		image.Rect(-4, -2, 13, 9),
	}
	for _, r := range rects {
		storage := image.NewYCbCr(image.Rect(min(0, r.Min.X), min(0, r.Min.Y), r.Max.X+4, r.Max.Y+4), image.YCbCrSubsampleRatio420)
		for i := range storage.Y {
			storage.Y[i] = uint8((i*29 + 7) & 0xff) //nolint:gosec // Test pattern.
		}
		for i := range storage.Cb {
			storage.Cb[i] = uint8((i*43 + 11) & 0xff) //nolint:gosec // Test pattern.
			storage.Cr[i] = uint8((i*53 + 19) & 0xff) //nolint:gosec // Test pattern.
		}
		src := storage.SubImage(r).(*image.YCbCr)
		got := image.NewPaletted(r, palette)
		mapPalettedYCbCr(got, src, lut)

		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				yi := src.YOffset(x, y)
				ci := src.COffset(x, y)
				rr, gg, bb := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
				want := lut[int(rr>>3)<<10|int(gg>>3)<<5|int(bb>>3)]
				if idx := got.ColorIndexAt(x, y); idx != want {
					t.Fatalf("rect=%v at (%d,%d): got %d, want %d", r, x, y, idx, want)
				}
			}
		}
	}
}

func TestScanZeroRunSIMDMatchesScalar(t *testing.T) {
	t.Parallel()
	lengths := []int{0, 1, 2, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 128, 1920}
	for _, n := range lengths {
		buf := make([]byte, n)
		// All-zero case.
		if got, want := scanZeroRun(buf), scanZeroRunScalar(buf); got != want || got != n {
			t.Fatalf("all-zero n=%d: got %d, want %d", n, got, want)
		}
		// Non-zero byte at key offsets (and every offset for n <= 65).
		positions := []int{0, 1, 7, 8, 15, 16, 31, 32, 33, 63, 64, n / 2, n - 1}
		if n <= 65 {
			positions = make([]int, n)
			for i := range n {
				positions[i] = i
			}
		}
		for _, pos := range positions {
			if pos < 0 || pos >= n {
				continue
			}
			buf[pos] = 0x2a
			got := scanZeroRun(buf)
			want := scanZeroRunScalar(buf)
			buf[pos] = 0
			if got != want || got != pos {
				t.Fatalf("n=%d pos=%d: got %d, want %d", n, pos, got, want)
			}
		}
	}
}

func TestOpaqueEncoderYCbCrMatchesReferencePaletted(t *testing.T) {
	t.Parallel()
	bounds := image.Rect(0, 0, 193, 73)
	src := image.NewYCbCr(bounds, image.YCbCrSubsampleRatio420)
	for i := range src.Y {
		src.Y[i] = uint8((i*29 + 13) & 0xff) //nolint:gosec // Deterministic test pattern.
	}
	for i := range src.Cb {
		src.Cb[i] = uint8((i*41 + 7) & 0xff)  //nolint:gosec // Deterministic test pattern.
		src.Cr[i] = uint8((i*59 + 19) & 0xff) //nolint:gosec // Deterministic test pattern.
	}

	var got bytes.Buffer
	enc := newOpaqueEncoder(&got)
	if err := enc.encode(src); err != nil {
		t.Fatalf("YCbCr encode: %v", err)
	}

	ref := image.NewPaletted(bounds, enc.Palette)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			yi := src.YOffset(x, y)
			ci := src.COffset(x, y)
			r, g, b := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
			ref.SetColorIndex(x, y, enc.LUT[int(r>>3)<<10|int(g>>3)<<5|int(b>>3)])
		}
	}
	var want bytes.Buffer
	if err := newOpaqueEncoder(&want).encode(ref); err != nil {
		t.Fatalf("reference paletted encode: %v", err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatalf("YCbCr encoded payload (%d bytes) differs from reference paletted payload (%d bytes)", got.Len(), want.Len())
	}
}
