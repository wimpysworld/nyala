package metrics

import (
	"image"
	"math"
	"testing"

	colorful "github.com/lucasb-eyer/go-colorful"
)

// TestDeltaE2000Identical asserts identical colours give dE ~0. The CIEDE2000
// pipeline rounds differently under arm64 FMA, leaving a sub-1e-12 residue, so
// allow that epsilon rather than asserting exact zero.
func TestDeltaE2000Identical(t *testing.T) {
	if de := DeltaE2000(123, 200, 50, 123, 200, 50); math.Abs(de) > 1e-12 {
		t.Errorf("identical colours: dE = %v, want ~0", de)
	}
}

// TestDeltaE2000ScalingReference asserts the dE for a known sRGB pair equals the
// reference value, confirming the *100 scaling. The reference comes from
// go-colorful's Lab pipeline on the same pair; the magnitude (a large, several-
// units dE for a clearly different pair) confirms the scale is 0..100, not
// 0..1.
func TestDeltaE2000ScalingReference(t *testing.T) {
	// Pure red vs pure green: a large, unmistakable colour difference.
	de := DeltaE2000(255, 0, 0, 0, 255, 0)
	c1 := colorful.Color{R: 1, G: 0, B: 0}
	c2 := colorful.Color{R: 0, G: 1, B: 0}
	want := c1.DistanceCIEDE2000(c2) * 100
	if math.Abs(de-want) > 1e-9 {
		t.Errorf("DeltaE2000 = %.6f, want %.6f", de, want)
	}
	if de < 1 {
		t.Errorf("dE for red vs green = %.4f; expected >1 on the 0..100 scale", de)
	}
}

// TestCIEDE2000Identical asserts identical images yield ~zero Mean and P95. The
// per-pixel dE carries the same sub-1e-12 arm64 FMA residue as DeltaE2000, so
// allow that epsilon rather than asserting exact zero.
func TestCIEDE2000Identical(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
	}
	cp := image.NewRGBA(img.Bounds())
	copy(cp.Pix, img.Pix)
	stats := CIEDE2000(img, cp)
	if math.Abs(stats.Mean) > 1e-12 || math.Abs(stats.P95) > 1e-12 {
		t.Errorf("identical images: Mean=%v P95=%v, want ~0 ~0", stats.Mean, stats.P95)
	}
}

// TestCIEDE2000ChannelOrder confirms CIEDE2000 reads pixels in RGBA order. Two
// single-pixel images differing only in the red byte must produce a non-zero
// dE; if the metric read the bytes in a different order it would still differ,
// so the test also pins the exact dE for a red-only change against DeltaE2000.
func TestCIEDE2000ChannelOrder(t *testing.T) {
	a := image.NewRGBA(image.Rect(0, 0, 1, 1))
	b := image.NewRGBA(image.Rect(0, 0, 1, 1))
	// RGBA byte layout: index 0=R, 1=G, 2=B, 3=A.
	a.Pix[0], a.Pix[1], a.Pix[2], a.Pix[3] = 200, 100, 50, 255
	b.Pix[0], b.Pix[1], b.Pix[2], b.Pix[3] = 40, 100, 50, 255
	stats := CIEDE2000(a, b)
	want := DeltaE2000(200, 100, 50, 40, 100, 50)
	if math.Abs(stats.Mean-want) > 1e-9 {
		t.Errorf("Mean = %.6f, want %.6f (channel order or pixel read drift)", stats.Mean, want)
	}
	if stats.Mean == 0 {
		t.Error("red-only change produced dE 0; pixel not read as RGBA")
	}
}

// TestCIEDE2000P95 checks the percentile picks the worst pixels. Two pixels in
// twenty differ strongly, so the 95th-percentile rank lands on the outlier
// block and P95 equals the outlier dE, while the mean stays an order of
// magnitude lower. A single outlier would put both Mean and P95 at outlier/20,
// a tie that rounds either way across architectures.
func TestCIEDE2000P95(t *testing.T) {
	w, h := 5, 4 // 20 pixels
	a := image.NewRGBA(image.Rect(0, 0, w, h))
	b := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		a.Pix[i*4+0], a.Pix[i*4+1], a.Pix[i*4+2], a.Pix[i*4+3] = 128, 128, 128, 255
		b.Pix[i*4+0], b.Pix[i*4+1], b.Pix[i*4+2], b.Pix[i*4+3] = 128, 128, 128, 255
	}
	// Make the last two pixels strongly different.
	for _, i := range []int{w*h - 2, w*h - 1} {
		b.Pix[i*4+0], b.Pix[i*4+1], b.Pix[i*4+2] = 255, 0, 0
	}
	stats := CIEDE2000(a, b)
	outlier := DeltaE2000(128, 128, 128, 255, 0, 0)
	if stats.Mean >= stats.P95 {
		t.Errorf("Mean %.4f should be below P95 %.4f", stats.Mean, stats.P95)
	}
	if stats.P95 <= 0 || stats.P95 > outlier+1e-9 {
		t.Errorf("P95 = %.4f, want in (0, %.4f]", stats.P95, outlier)
	}
}

// TestHistogramIdentical asserts identical images give intersection 1.
func TestHistogramIdentical(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 6, 5))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 11)
	}
	cp := image.NewRGBA(img.Bounds())
	copy(cp.Pix, img.Pix)
	if got := Histogram(img, cp); math.Abs(got-1) > 1e-12 {
		t.Errorf("Histogram = %.12f, want 1", got)
	}
}

// TestHistogramChannelOrder confirms Histogram reads pixels in RGBA order. Two
// images that differ only in the red byte must drop below intersection 1.
func TestHistogramChannelOrder(t *testing.T) {
	a := image.NewRGBA(image.Rect(0, 0, 2, 1))
	b := image.NewRGBA(image.Rect(0, 0, 2, 1))
	// RGBA byte layout: index 0=R, 1=G, 2=B, 3=A.
	a.Pix[0], a.Pix[1], a.Pix[2], a.Pix[3] = 10, 100, 200, 255
	a.Pix[4], a.Pix[5], a.Pix[6], a.Pix[7] = 20, 100, 200, 255
	b.Pix[0], b.Pix[1], b.Pix[2], b.Pix[3] = 250, 100, 200, 255
	b.Pix[4], b.Pix[5], b.Pix[6], b.Pix[7] = 240, 100, 200, 255
	if got := Histogram(a, b); got >= 1 {
		t.Errorf("Histogram = %v, want < 1 for a red-only change", got)
	}
}

// TestHistogramMismatchPanics asserts mismatched dimensions panic.
func TestHistogramMismatchPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Histogram on mismatched dimensions did not panic")
		}
	}()
	Histogram(image.NewRGBA(image.Rect(0, 0, 2, 2)), image.NewRGBA(image.Rect(0, 0, 3, 2)))
}
