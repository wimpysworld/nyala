package palette

import (
	"image"
	"image/color"
)

// Sample builds this frame's palette sample and retains the downsample
// scratch. The sample feeds both the drift test and re-quantisation, so it is
// built every frame regardless of whether the retained palette is reused.
func (e *Engine) Sample(rgba *image.RGBA) *image.RGBA {
	src, sample := SampleInto(rgba, e.sample)
	e.sample = sample
	return src
}

// SampleYCbCr builds this frame's RGBA palette sample directly from a native
// YCbCr frame and retains the downsample scratch. It produces the same sampled
// pixels as converting the whole frame to RGBA and calling Sample, without
// materialising a full-resolution RGBA plane.
func (e *Engine) SampleYCbCr(src *image.YCbCr) *image.RGBA {
	sample := SampleYCbCrInto(src, e.sample)
	e.sample = sample
	return sample
}

// SampleYCbCrInto samples at most 64K pixels directly from a native YCbCr
// frame into an RGBA scratch image, using the same fixed-phase stride as
// SampleInto and bit-exact image/color.YCbCrToRGB conversion.
func SampleYCbCrInto(src *image.YCbCr, sample *image.RGBA) *image.RGBA {
	const budget = 1 << 16
	bounds := src.Bounds()
	bw, bh := bounds.Dx(), bounds.Dy()
	step := 1
	width, height := bw, bh
	if bw*bh > budget {
		step = 2
		width, height = max(1, bw/step), max(1, bh/step)
		for width > budget/height {
			step++
			width, height = max(1, bw/step), max(1, bh/step)
		}
	}
	sampleBounds := image.Rect(0, 0, width, height)
	if sample == nil || sample.Bounds() != sampleBounds {
		sample = image.NewRGBA(sampleBounds)
	}
	for y := range height {
		sy := bounds.Min.Y + y*step
		dstOffset := sample.PixOffset(0, y)
		for x := range width {
			sx := bounds.Min.X + x*step
			yi := src.YOffset(sx, sy)
			ci := src.COffset(sx, sy)
			r, g, b := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
			sample.Pix[dstOffset] = r
			sample.Pix[dstOffset+1] = g
			sample.Pix[dstOffset+2] = b
			sample.Pix[dstOffset+3] = 0xff
			dstOffset += 4
		}
	}
	return sample
}

// SampleInto returns the image the quantiser and drift test read: the
// frame itself when it is within the 64K pixel budget, otherwise a fixed-phase
// strided downsample written into the reusable sample scratch. It also returns
// the (possibly reallocated) scratch.
func SampleInto(rgba, sample *image.RGBA) (*image.RGBA, *image.RGBA) {
	const budget = 1 << 16
	bounds := rgba.Bounds()
	if bounds.Dx()*bounds.Dy() <= budget {
		return rgba, sample
	}
	step := 2
	width, height := max(1, bounds.Dx()/step), max(1, bounds.Dy()/step)
	for width > budget/height {
		step++
		width, height = max(1, bounds.Dx()/step), max(1, bounds.Dy()/step)
	}
	sampleBounds := image.Rect(0, 0, width, height)
	if sample == nil || sample.Bounds() != sampleBounds {
		sample = image.NewRGBA(sampleBounds)
	}
	for y := range height {
		dstOffset := sample.PixOffset(0, y)
		for x := range width {
			srcOffset := rgba.PixOffset(bounds.Min.X+x*step, bounds.Min.Y+y*step)
			copy(sample.Pix[dstOffset:dstOffset+4], rgba.Pix[srcOffset:srcOffset+4])
			dstOffset += 4
		}
	}
	return sample, sample
}
