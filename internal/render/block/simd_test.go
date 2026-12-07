package block

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"reflect"
	"testing"
)

// TestSampleRow420SIMDMatchesScalar checks bit-exact parity between the SIMD
// sampleRow420 kernels and the pure-Go scalar fallback across step 4/5/8 and
// non-uniform steps, edge cell widths (1..33, 64, 384, 688), odd and unaligned
// widths, non-zero sub-rectangles (even and odd origins), with and without a
// sample RGBA output plane, and across boundary Y/Cb/Cr values.
func TestSampleRow420SIMDMatchesScalar(t *testing.T) {
	if !useBlockSIMD {
		t.Skip("SIMD path inactive on this CPU/target")
	}
	origSIMD := useBlockSIMD
	t.Cleanup(func() { useBlockSIMD = origSIMD })

	runCompare := func(t *testing.T, src *image.YCbCr, dstW, dstH int, withSample bool) {
		t.Helper()
		sampler := newYCbCrSampler(src, dstW, dstH)
		if !sampler.canSampleRow420(dstW, dstH) {
			t.Fatalf("canSampleRow420(%d, %d) = false for %v", dstW, dstH, src.Rect)
		}
		got := make([]color.RGBA, dstW)
		want := make([]color.RGBA, dstW)
		sY := make([]uint32, dstW)
		sCb := make([]uint32, dstW)
		sCr := make([]uint32, dstW)
		var gotSample, wantSample *image.RGBA
		if withSample {
			gotSample = image.NewRGBA(image.Rect(0, 0, dstW, dstH))
			wantSample = image.NewRGBA(image.Rect(0, 0, dstW, dstH))
		}
		for dy := range dstH {
			useBlockSIMD = true
			sampler.sampleRow420(got, gotSample, dy, sY, sCb, sCr)

			useBlockSIMD = false
			sampler.sampleRow420(want, wantSample, dy, sY, sCb, sCr)
			useBlockSIMD = true

			if !reflect.DeepEqual(got, want) {
				for dx := range dstW {
					if got[dx] != want[dx] {
						t.Fatalf("row %d col %d (dstW=%d rect=%v): simd=%+v want=%+v",
							dy, dx, dstW, src.Rect, got[dx], want[dx])
					}
				}
			}
		}
		if withSample && !bytes.Equal(gotSample.Pix, wantSample.Pix) {
			t.Fatalf("sample RGBA plane differs for dst=%dx%d rect=%v", dstW, dstH, src.Rect)
		}
	}

	// 1. Edge cell widths across step 4, 5, 8 (and non-uniform step 7), both
	// with and without sample plane.
	widths := []int{1, 2, 3, 4, 5, 7, 8, 9, 15, 16, 17, 31, 32, 33, 64, 384, 688}
	for _, step := range []int{4, 5, 8, 7} {
		for _, dstW := range widths {
			if dstW > 64 && step != 5 {
				continue
			}
			sw := dstW * step
			sh := 20
			if step == 7 {
				sw = dstW*5 + 3 // force non-uniform sw%dstW != 0
			}
			t.Run(fmt.Sprintf("step%d_w%d", step, dstW), func(t *testing.T) {
				src := patternedPaddedYCbCr420(image.Rect(0, 0, sw, sh), 7)
				runCompare(t, src, dstW, 4, false)
				runCompare(t, src, dstW, 4, true)
			})
		}
	}

	// 2. Non-zero sub-rectangles: even origin (SIMD chroma) and odd origin
	// (scalar chroma fallback), plus negative even/odd origins.
	subRects := []struct {
		name string
		full image.Rectangle
		crop image.Rectangle
		dstW int
		dstH int
	}{
		{"even_origin_step5", image.Rect(0, 0, 140, 40), image.Rect(4, 6, 84, 30), 16, 6},
		{"odd_origin_step5", image.Rect(0, 0, 140, 40), image.Rect(3, 5, 83, 29), 16, 6},
		{"even_origin_step4", image.Rect(0, 0, 140, 40), image.Rect(6, 4, 70, 28), 16, 6},
		{"odd_origin_step8", image.Rect(0, 0, 180, 40), image.Rect(5, 3, 133, 27), 16, 6},
		{"negative_origin_step5", image.Rect(-100, -40, -2, -2), image.Rect(-90, -34, -10, -10), 16, 6},
	}
	for _, tc := range subRects {
		t.Run(tc.name, func(t *testing.T) {
			base := patternedYCbCr(tc.full, image.YCbCrSubsampleRatio420)
			sub := base.SubImage(tc.crop).(*image.YCbCr)
			runCompare(t, sub, tc.dstW, tc.dstH, true)
		})
	}

	// 3. Boundary Y/Cb/Cr sample values (0, 1, 127, 128, 129, 254, 255) for step 4, 5, 8.
	vals := []uint8{0, 1, 127, 128, 129, 254, 255}
	for _, step := range []int{4, 5, 8} {
		t.Run(fmt.Sprintf("boundary_step%d", step), func(t *testing.T) {
			dstW := 24
			sw := dstW * step
			sh := 16
			src := image.NewYCbCr(image.Rect(0, 0, sw, sh), image.YCbCrSubsampleRatio420)
			idx := 0
			for y := range sh {
				for x := range sw {
					src.Y[src.YOffset(x, y)] = vals[idx%len(vals)]
					ci := src.COffset(x, y)
					src.Cb[ci] = vals[(idx/len(vals))%len(vals)]
					src.Cr[ci] = vals[(idx/(len(vals)*len(vals)))%len(vals)]
					idx++
				}
			}
			runCompare(t, src, dstW, 4, true)
		})
	}
}
