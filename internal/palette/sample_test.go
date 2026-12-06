package palette

import (
	"image"
	"image/color"
	"testing"
)

func TestSamplePaletteExtremeAspectRatio(t *testing.T) {
	t.Parallel()
	const height = 65537
	src := image.NewRGBA(image.Rect(0, 0, 1, height))
	for y := range height {
		src.SetRGBA(0, y, color.RGBA{R: uint8(y), G: uint8(y >> 8), B: uint8(y >> 4), A: 0xff})
	}

	var engine Engine
	sample := engine.Sample(src)
	engine.Requantise(src.Bounds(), sample, paletteColours)
	if len(engine.Palette) == 0 || len(engine.Palette) > paletteColours {
		t.Fatalf("Requantise() returned %d colours, want 1..%d", len(engine.Palette), paletteColours)
	}
}

func TestSampleIntoReusesScratch(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1024, 128))
	for i := range src.Pix {
		src.Pix[i] = uint8(i)
	}
	got, sample := SampleInto(src, nil)
	if sample == nil || got != sample {
		t.Fatal("SampleInto() did not allocate sample scratch for an image over budget")
	}
	want := sample
	got, sample = SampleInto(src, sample)
	if sample != want || got != want {
		t.Fatal("SampleInto() replaced same-size sample scratch")
	}
}
