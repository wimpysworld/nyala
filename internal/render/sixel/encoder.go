// This file derives from mattn/go-sixel v0.0.12, sixel.go.
// Copyright (c) 2021 Yasuhiro Matsumoto. See LICENSE.go-sixel.

package sixel

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"strconv"
	"sync"

	"github.com/wimpysworld/nyala/internal/palette"
)

const (
	repeatLimit = 8192

	parallelBandWorkThreshold = 39_000_000
	parallelMapPixelThreshold = 500_000
)

var colourSelectTable = buildColourSelectTable()

func buildColourSelectTable() [256]string {
	var t [256]string
	for i := range t {
		t[i] = "#" + strconv.Itoa(i)
	}
	return t
}

type bandScratch struct {
	out    []byte
	bitset []byte
}

// opaqueEncoder is the subset of mattn/go-sixel's encoder used by Nyala.
// CDP frames are composited and opaque, so it omits alpha handling.
// It is stateful and must not be used concurrently.
type opaqueEncoder struct {
	w io.Writer

	outScratch []byte
	band       []bandScratch
	rgba       *image.RGBA
	paletted   *image.Paletted

	// Engine owns the retained adaptive palette, its LUT, and the drift test.
	// It is held by value so the frame path pays no extra indirection.
	palette.Engine
}

func newOpaqueEncoder(w io.Writer) *opaqueEncoder { return &opaqueEncoder{w: w} }

func (e *opaqueEncoder) encode(img image.Image) error {
	const colours = 256
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width == 0 || height == 0 {
		return nil
	}
	e.dropResizedScratch(bounds)
	var paletted *image.Paletted
	var rgba *image.RGBA
	var ycbcr *image.YCbCr
	var exact bool
	switch p := img.(type) {
	case *image.Paletted:
		if len(p.Palette) <= colours {
			paletted = p
			exact = true
		} else {
			rgba = e.toRGBA(p)
		}
	case *image.NRGBA:
		paletted, exact = palettedFromOpaquePixelsInto(e.paletted, p.Bounds(), p.Pix, p.PixOffset, colours-1)
		e.paletted = paletted
		if !exact {
			rgba = e.toRGBA(p)
		}
	case *image.RGBA:
		paletted, exact = palettedFromOpaquePixelsInto(e.paletted, p.Bounds(), p.Pix, p.PixOffset, colours-1)
		e.paletted = paletted
		rgba = p
	case *image.YCbCr:
		ycbcr = p
	default:
		return fmt.Errorf("unsupported image type %T", img)
	}
	if !exact {
		var sample *image.RGBA
		if ycbcr != nil {
			sample = e.SampleYCbCr(ycbcr)
		} else {
			sample = e.Sample(rgba)
		}
		if !e.Reuse(bounds, sample) {
			e.Requantise(bounds, sample, colours-1)
		}
		framePalette := e.Palette
		if paletted == nil {
			paletted = reusablePaletted(e.paletted, bounds, framePalette)
			e.paletted = paletted
		} else {
			paletted.Palette = framePalette
		}
		if ycbcr != nil {
			mapPalettedYCbCr(paletted, ycbcr, e.LUT)
		} else {
			mapPaletted(paletted, rgba, e.LUT)
		}
	} else {
		// Leaving the adaptive path invalidates the retained palette; the
		// next adaptive frame re-quantises from scratch.
		e.Invalidate()
	}

	paletteSize := len(paletted.Palette)
	out := e.outScratch[:0]
	if outCap := width*height/2 + paletteSize*16 + 64; cap(out) < outCap {
		out = make([]byte, 0, outCap)
	}
	out = append(out, "\033P0;0;8q\"1;1;"...)
	out = strconv.AppendInt(out, int64(width), 10)
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(height), 10)
	for n, colour := range paletted.Palette {
		r, g, b, _ := colour.RGBA()
		out = appendColourRegister(out, n, r*100/0xffff, g*100/0xffff, b*100/0xffff)
	}

	out = e.appendBands(out, paletted)
	out = append(out, 0x1b, 0x5c)
	e.outScratch = out[:0]
	_, err := e.w.Write(out)
	return err
}

func (e *opaqueEncoder) dropResizedScratch(bounds image.Rectangle) {
	if e.rgba != nil && e.rgba.Bounds() != bounds {
		e.rgba = nil
	}
	if e.paletted != nil && e.paletted.Bounds() != bounds {
		e.paletted = nil
	}
}

func (e *opaqueEncoder) appendBands(dst []byte, paletted *image.Paletted) []byte {
	bounds := paletted.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	bandCount := (height + 5) / 6
	workers := palette.WorkerCount()
	if !parallelBands(len(paletted.Palette), width, bandCount, workers) {
		e.growBandScratch(1)
		return appendBandRange(dst, paletted, &e.band[0], 0, bandCount)
	}
	needed := (parallelBandWorkThreshold + width*bandCount - 1) / (width * bandCount)
	if !hasAtLeastColours(paletted, needed) {
		e.growBandScratch(1)
		return appendBandRange(dst, paletted, &e.band[0], 0, bandCount)
	}
	return e.appendBandsParallel(dst, paletted, workers)
}

func (e *opaqueEncoder) appendBandsParallel(dst []byte, paletted *image.Paletted, workers int) []byte {
	height := paletted.Bounds().Dy()
	bandCount := (height + 5) / 6
	completeBands := height / 6
	workers = min(workers, completeBands)
	e.growBandScratch(workers)
	var wg sync.WaitGroup
	for worker := range workers {
		lo, hi := completeBands*worker/workers, completeBands*(worker+1)/workers
		wg.Go(func() {
			scratch := &e.band[worker]
			scratch.out = appendBandRange(scratch.out[:0], paletted, scratch, lo, hi)
		})
	}
	wg.Wait()
	for worker := range workers {
		dst = append(dst, e.band[worker].out...)
	}
	if completeBands < bandCount {
		dst = appendBandRange(dst, paletted, &e.band[0], completeBands, bandCount)
	}
	return dst
}

func (e *opaqueEncoder) growBandScratch(count int) {
	if cap(e.band) < count {
		e.band = append(e.band[:cap(e.band)], make([]bandScratch, count-cap(e.band))...)
	}
	e.band = e.band[:count]
}

func parallelBands(presentColours, width, bandCount, workers int) bool {
	return workers > 1 && bandCount >= 120 && presentColours*width*bandCount >= parallelBandWorkThreshold
}

func hasAtLeastColours(paletted *image.Paletted, needed int) bool {
	if needed <= 0 {
		return true
	}
	var present [256]bool
	count := 0
	bounds := paletted.Bounds()
	w := bounds.Dx()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		offset := paletted.PixOffset(bounds.Min.X, y)
		for _, pix := range paletted.Pix[offset : offset+w] {
			if !present[pix] {
				present[pix] = true
				count++
				if count >= needed {
					return true
				}
			}
		}
	}
	return false
}

func appendBandRange(dst []byte, paletted *image.Paletted, scratch *bandScratch, first, last int) []byte {
	srcBounds := paletted.Bounds()
	width := srcBounds.Dx()
	height := srcBounds.Dy()
	paletteSize := min(len(paletted.Palette), 256)
	bufSize := width * paletteSize
	buf := scratch.bitset
	if cap(buf) < bufSize {
		buf = make([]byte, bufSize)
	} else {
		buf = buf[:bufSize]
	}
	var left [256]int
	var right [256]int
	for z := first; z < last; z++ {
		if z > 0 {
			dst = append(dst, '-')
		}
		for i := range paletteSize {
			left[i] = width
			right[i] = -1
		}
		y0 := z * 6
		if y0+5 < height {
			o0 := paletted.PixOffset(srcBounds.Min.X, srcBounds.Min.Y+y0)
			o1 := paletted.PixOffset(srcBounds.Min.X, srcBounds.Min.Y+y0+1)
			o2 := paletted.PixOffset(srcBounds.Min.X, srcBounds.Min.Y+y0+2)
			o3 := paletted.PixOffset(srcBounds.Min.X, srcBounds.Min.Y+y0+3)
			o4 := paletted.PixOffset(srcBounds.Min.X, srcBounds.Min.Y+y0+4)
			o5 := paletted.PixOffset(srcBounds.Min.X, srcBounds.Min.Y+y0+5)
			r0 := paletted.Pix[o0 : o0+width : o0+width]
			r1 := paletted.Pix[o1 : o1+width : o1+width]
			r2 := paletted.Pix[o2 : o2+width : o2+width]
			r3 := paletted.Pix[o3 : o3+width : o3+width]
			r4 := paletted.Pix[o4 : o4+width : o4+width]
			r5 := paletted.Pix[o5 : o5+width : o5+width]
			for x := range width {
				p0 := r0[x]
				p1 := r1[x]
				p2 := r2[x]
				p3 := r3[x]
				p4 := r4[x]
				p5 := r5[x]
				if (p0^p1)|(p0^p2)|(p0^p3)|(p0^p4)|(p0^p5) == 0 {
					if right[p0] < 0 {
						left[p0] = x
					}
					right[p0] = x
					buf[width*int(p0)+x] = 0x3f
					continue
				}
				if right[p0] < 0 {
					left[p0] = x
				}
				right[p0] = x
				buf[width*int(p0)+x] |= 1
				if right[p1] < 0 {
					left[p1] = x
				}
				right[p1] = x
				buf[width*int(p1)+x] |= 2
				if right[p2] < 0 {
					left[p2] = x
				}
				right[p2] = x
				buf[width*int(p2)+x] |= 4
				if right[p3] < 0 {
					left[p3] = x
				}
				right[p3] = x
				buf[width*int(p3)+x] |= 8
				if right[p4] < 0 {
					left[p4] = x
				}
				right[p4] = x
				buf[width*int(p4)+x] |= 16
				if right[p5] < 0 {
					left[p5] = x
				}
				right[p5] = x
				buf[width*int(p5)+x] |= 32
			}
		} else {
			for p := range 6 {
				y := y0 + p
				if y >= height {
					break
				}
				rowMask := byte(1 << uint(p))
				offset := paletted.PixOffset(srcBounds.Min.X, srcBounds.Min.Y+y)
				row := paletted.Pix[offset : offset+width : offset+width]
				for x, pix := range row {
					left[pix] = min(left[pix], x)
					right[pix] = max(right[pix], x)
					buf[width*int(pix)+x] |= rowMask
				}
			}
		}
		firstInBand := true
		for n := range paletteSize {
			if right[n] < 0 {
				continue
			}
			if !firstInBand {
				dst = append(dst, '$')
			}
			firstInBand = false
			dst = appendColourSelect(dst, n)
			l, r := left[n], right[n]+1
			if l > 0 {
				dst = appendRun(dst, 0, l)
			}
			base := width * n
			plane := buf[base : base+r : base+r]
			x := l
			for x < r {
				ch := plane[x]
				if ch == 0 {
					z0 := x
					x++
					if x < r && plane[x] == 0 {
						x += scanZeroRun(plane[x:r])
					}
					dst = appendRun(dst, 0, x-z0)
					continue
				}
				c0 := x
				plane[x] = 0
				x++
				for x < r && plane[x] == ch {
					plane[x] = 0
					x++
				}
				dst = appendRun(dst, ch, x-c0)
			}
		}
	}
	scratch.bitset = buf
	return dst
}

func appendColourRegister(dst []byte, n int, r, g, b uint32) []byte {
	dst = appendColourSelect(dst, n)
	dst = append(dst, ';', '2', ';')
	dst = appendSmallInt(dst, int(r))
	dst = append(dst, ';')
	dst = appendSmallInt(dst, int(g))
	dst = append(dst, ';')
	return appendSmallInt(dst, int(b))
}

func appendColourSelect(dst []byte, n int) []byte {
	if n >= 0 && n < len(colourSelectTable) {
		return append(dst, colourSelectTable[n]...)
	}
	dst = append(dst, '#')
	return strconv.AppendInt(dst, int64(n), 10)
}

func appendSmallInt(dst []byte, v int) []byte {
	switch {
	case v < 10:
		return append(dst, byte('0'+v)) //nolint:gosec // single ASCII digit
	case v < 100:
		return append(dst, byte('0'+v/10), byte('0'+v%10)) //nolint:gosec // two ASCII digits
	case v < 1000:
		return append(dst, byte('0'+v/100), byte('0'+(v/10)%10), byte('0'+v%10)) //nolint:gosec // three ASCII digits
	case v < 10000:
		return append(dst, byte('0'+v/1000), byte('0'+(v/100)%10), byte('0'+(v/10)%10), byte('0'+v%10)) //nolint:gosec // four ASCII digits
	default:
		return strconv.AppendInt(dst, int64(v), 10)
	}
}

func appendRun(dst []byte, ch byte, count int) []byte {
	if count == 0 {
		return dst
	}
	sixel := 63 + ch
	for ; count > repeatLimit; count -= repeatLimit {
		dst = append(dst, '!', '8', '1', '9', '2', sixel)
	}
	switch count {
	case 1:
		return append(dst, sixel)
	case 2:
		return append(dst, sixel, sixel)
	case 3:
		return append(dst, sixel, sixel, sixel)
	default:
		dst = append(dst, '!')
		dst = appendSmallInt(dst, count)
		return append(dst, sixel)
	}
}

func (e *opaqueEncoder) toRGBA(img image.Image) *image.RGBA {
	bounds := img.Bounds()
	if e.rgba == nil || e.rgba.Bounds() != bounds || e.rgba.Stride != bounds.Dx()*4 || len(e.rgba.Pix) != bounds.Dx()*bounds.Dy()*4 {
		e.rgba = image.NewRGBA(bounds)
	}
	draw.Draw(e.rgba, bounds, img, bounds.Min, draw.Src)
	return e.rgba
}

func mapPaletted(dst *image.Paletted, src *image.RGBA, lut []uint8) {
	bounds := src.Bounds()
	workers := palette.WorkerCount()
	if !parallelMapping(bounds.Dx()*bounds.Dy(), workers) {
		mapPalettedRows(dst, src, lut, bounds.Min.Y, bounds.Max.Y)
		return
	}
	workers = min(workers, bounds.Dy())
	var wg sync.WaitGroup
	for worker := range workers {
		lo := bounds.Min.Y + bounds.Dy()*worker/workers
		hi := bounds.Min.Y + bounds.Dy()*(worker+1)/workers
		wg.Go(func() {
			mapPalettedRows(dst, src, lut, lo, hi)
		})
	}
	wg.Wait()
}

func parallelMapping(pixels, workers int) bool {
	return workers > 1 && pixels >= parallelMapPixelThreshold
}

func mapPalettedRows(dst *image.Paletted, src *image.RGBA, lut []uint8, first, last int) {
	bounds := src.Bounds()
	w := bounds.Dx()
	lutTable := lut[:1<<15]
	for y := first; y < last; y++ {
		srcOffset := src.PixOffset(bounds.Min.X, y)
		dstOffset := dst.PixOffset(bounds.Min.X, y)
		srcRow := src.Pix[srcOffset : srcOffset+w*4 : srcOffset+w*4]
		dstRow := dst.Pix[dstOffset : dstOffset+w : dstOffset+w]
		for x := range w {
			p := x * 4
			dstRow[x] = lutTable[int(srcRow[p]>>3)<<10|int(srcRow[p+1]>>3)<<5|int(srcRow[p+2]>>3)]
		}
	}
}

func mapPalettedYCbCr(dst *image.Paletted, src *image.YCbCr, lut []uint8) {
	bounds := src.Bounds()
	workers := palette.WorkerCount()
	if !parallelMapping(bounds.Dx()*bounds.Dy(), workers) {
		mapPalettedYCbCrRows(dst, src, lut, bounds.Min.Y, bounds.Max.Y)
		return
	}
	workers = min(workers, bounds.Dy())
	var wg sync.WaitGroup
	for worker := range workers {
		lo := bounds.Min.Y + bounds.Dy()*worker/workers
		hi := bounds.Min.Y + bounds.Dy()*(worker+1)/workers
		wg.Go(func() {
			mapPalettedYCbCrRows(dst, src, lut, lo, hi)
		})
	}
	wg.Wait()
}

func mapPalettedYCbCrRows(dst *image.Paletted, src *image.YCbCr, lut []uint8, first, last int) {
	bounds := src.Bounds()
	w := bounds.Dx()
	lutTable := lut[:1<<15]
	if src.SubsampleRatio == image.YCbCrSubsampleRatio420 && bounds.Min.X >= 0 && bounds.Min.Y >= 0 && bounds.Min.X%2 == 0 {
		cw := (w + 1) / 2
		pairs := w / 2
		y := first
		if y < last && y&1 != 0 {
			mapPalettedYCbCr420Row(dst, src, lutTable, bounds.Min.X, w, cw, pairs, y)
			y++
		}
		for ; y+1 < last; y += 2 {
			yOff0 := src.YOffset(bounds.Min.X, y)
			yOff1 := src.YOffset(bounds.Min.X, y+1)
			cOff := src.COffset(bounds.Min.X, y)
			dOff0 := dst.PixOffset(bounds.Min.X, y)
			dOff1 := dst.PixOffset(bounds.Min.X, y+1)
			yRow0 := src.Y[yOff0 : yOff0+w : yOff0+w]
			yRow1 := src.Y[yOff1 : yOff1+w : yOff1+w]
			cbRow := src.Cb[cOff : cOff+cw : cOff+cw]
			crRow := src.Cr[cOff : cOff+cw : cOff+cw]
			dstRow0 := dst.Pix[dOff0 : dOff0+w : dOff0+w]
			dstRow1 := dst.Pix[dOff1 : dOff1+w : dOff1+w]
			mapYCbCr420PairRow(dstRow0, dstRow1, yRow0, yRow1, cbRow, crRow, lutTable, pairs)
			if w&1 != 0 {
				x := w - 1
				cb1 := int32(cbRow[pairs]) - 128
				cr1 := int32(crRow[pairs]) - 128
				rCr := 91881 * cr1
				gCbCr := -22554*cb1 - 46802*cr1
				bCb := 116130 * cb1
				dstRow0[x] = lutTable[ycbcrLUTKey(yRow0[x], rCr, gCbCr, bCb)]
				dstRow1[x] = lutTable[ycbcrLUTKey(yRow1[x], rCr, gCbCr, bCb)]
			}
		}
		if y < last {
			mapPalettedYCbCr420Row(dst, src, lutTable, bounds.Min.X, w, cw, pairs, y)
		}
		return
	}
	for y := first; y < last; y++ {
		dOff := dst.PixOffset(bounds.Min.X, y)
		dstRow := dst.Pix[dOff : dOff+w : dOff+w]
		for x := range w {
			sx := bounds.Min.X + x
			yi := src.YOffset(sx, y)
			ci := src.COffset(sx, y)
			r, g, b := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
			dstRow[x] = lutTable[int(r>>3)<<10|int(g>>3)<<5|int(b>>3)]
		}
	}
}

func mapPalettedYCbCr420Row(dst *image.Paletted, src *image.YCbCr, lutTable []uint8, minX, w, cw, pairs, y int) {
	yOff := src.YOffset(minX, y)
	cOff := src.COffset(minX, y)
	dOff := dst.PixOffset(minX, y)
	yRow := src.Y[yOff : yOff+w : yOff+w]
	cbRow := src.Cb[cOff : cOff+cw : cOff+cw]
	crRow := src.Cr[cOff : cOff+cw : cOff+cw]
	dstRow := dst.Pix[dOff : dOff+w : dOff+w]
	for cx := range pairs {
		cb1 := int32(cbRow[cx]) - 128
		cr1 := int32(crRow[cx]) - 128
		rCr := 91881 * cr1
		gCbCr := -22554*cb1 - 46802*cr1
		bCb := 116130 * cb1

		x := cx * 2
		dstRow[x] = lutTable[ycbcrLUTKey(yRow[x], rCr, gCbCr, bCb)]
		dstRow[x+1] = lutTable[ycbcrLUTKey(yRow[x+1], rCr, gCbCr, bCb)]
	}
	if w&1 != 0 {
		x := w - 1
		cb1 := int32(cbRow[pairs]) - 128
		cr1 := int32(crRow[pairs]) - 128
		dstRow[x] = lutTable[ycbcrLUTKey(yRow[x], 91881*cr1, -22554*cb1-46802*cr1, 116130*cb1)]
	}
}

// ycbcrLUTKey matches color.YCbCrToRGB bit-for-bit and packs the top 5 bits of
// R, G, and B directly into the 15-bit RGB555 LUT index.
func ycbcrLUTKey(y uint8, rCr, gCbCr, bCb int32) int {
	yy1 := int32(y) * 0x10101
	r := min(max((yy1+rCr)>>19, 0), 31)
	g := min(max((yy1+gCbCr)>>19, 0), 31)
	b := min(max((yy1+bCb)>>19, 0), 31)
	return int(r)<<10 | int(g)<<5 | int(b)
}

func palettedFromOpaquePixelsInto(dst *image.Paletted, bounds image.Rectangle, pix []byte, offset func(int, int) int, maxColours int) (*image.Paletted, bool) {
	palette := make(color.Palette, 1, maxColours+1)
	palette[0] = color.RGBA{}
	indexes := make(map[uint32]uint8, maxColours)
	dst = reusablePaletted(dst, bounds, palette)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		srcOffset := offset(bounds.Min.X, y)
		dstOffset := dst.PixOffset(bounds.Min.X, y)
		row := pix[srcOffset : srcOffset+bounds.Dx()*4]
		for x := range bounds.Dx() {
			base := x * 4
			key := uint32(row[base])<<24 | uint32(row[base+1])<<16 | uint32(row[base+2])<<8 | 0xff
			idx, ok := indexes[key]
			if !ok {
				if len(palette) > maxColours {
					return dst, false
				}
				idx = uint8(len(palette)) //nolint:gosec // The 255-colour limit bounds the index.
				indexes[key] = idx
				palette = append(palette, color.RGBA{R: row[base], G: row[base+1], B: row[base+2], A: 0xff})
			}
			dst.Pix[dstOffset+x] = idx
		}
	}
	dst.Palette = palette
	return dst, true
}

func reusablePaletted(dst *image.Paletted, bounds image.Rectangle, palette color.Palette) *image.Paletted {
	if dst == nil || dst.Bounds() != bounds || dst.Stride != bounds.Dx() || len(dst.Pix) != bounds.Dx()*bounds.Dy() {
		return image.NewPaletted(bounds, palette)
	}
	dst.Palette = palette
	return dst
}
