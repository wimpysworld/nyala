package palette

import (
	"image"
	"image/color"
)

const histSize = 1 << 15

type histBin struct {
	r5, g5, b5 uint8
	wt         int32
	sr, sg, sb int32
}

type mcBox struct {
	lo, hi     int
	wt         int32
	minR, maxR uint8
	minG, maxG uint8
	minB, maxB uint8
	maxSpan    uint8
	axis       uint8
}

// medianCutScratch holds reusable RGB555 histogram storage for pure-Go
// histogram median-cut quantisation. Moments accumulate exact 8-bit channel
// sums so flat colours reproduce without 5-bit bin-centre bias, and only
// occupied bins are touched during clearing and splitting.
type medianCutScratch struct {
	wt   [histSize]int32
	sr   [histSize]int32
	sg   [histSize]int32
	sb   [histSize]int32
	used []uint16
	bins []histBin
}

// Quantise builds an adaptive palette of at most maxColours entries from
// sample using RGB555 histogram median-cut quantisation, replacing any prior
// elements in dst.
func Quantise(dst color.Palette, sample *image.RGBA, maxColours int) color.Palette {
	var s medianCutScratch
	return s.quantise(dst, sample, maxColours)
}

// quantise builds an adaptive palette of at most maxColours entries from
// sample by partitioning occupied RGB555 histogram bins along their widest
// channel at the pixel-count median, prioritising the widest remaining box
// (tie-broken by pixel count).
func (s *medianCutScratch) quantise(dst color.Palette, sample *image.RGBA, maxColours int) color.Palette {
	dst = dst[:0]
	if maxColours <= 0 || sample == nil {
		return dst
	}
	bounds := sample.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return dst
	}
	if maxColours > 256 {
		maxColours = 256
	}

	s.used = s.used[:0]
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		off := sample.PixOffset(bounds.Min.X, y)
		row := sample.Pix[off : off+w*4 : off+w*4]
		for p := 0; p < len(row); p += 4 {
			r := int32(row[p])
			g := int32(row[p+1])
			b := int32(row[p+2])
			key := uint16(r>>3)<<10 | uint16(g>>3)<<5 | uint16(b>>3) //nolint:gosec // 8-bit channel shifted right 3 fits in 5 bits.
			if s.wt[key] == 0 {
				s.used = append(s.used, key)
			}
			s.wt[key]++
			s.sr[key] += r
			s.sg[key] += g
			s.sb[key] += b
		}
	}

	nBins := len(s.used)
	if nBins == 0 {
		return dst
	}
	if cap(s.bins) < nBins {
		s.bins = make([]histBin, nBins)
	} else {
		s.bins = s.bins[:nBins]
	}

	var totalWt int32
	minR, minG, minB := uint8(31), uint8(31), uint8(31)
	maxR, maxG, maxB := uint8(0), uint8(0), uint8(0)
	for i, key := range s.used {
		r5 := uint8(key >> 10)
		g5 := uint8((key >> 5) & 31)
		b5 := uint8(key & 31)
		wt := s.wt[key]
		s.bins[i] = histBin{
			r5: r5,
			g5: g5,
			b5: b5,
			wt: wt,
			sr: s.sr[key],
			sg: s.sg[key],
			sb: s.sb[key],
		}
		s.wt[key] = 0
		s.sr[key] = 0
		s.sg[key] = 0
		s.sb[key] = 0

		totalWt += wt
		minR = min(minR, r5)
		maxR = max(maxR, r5)
		minG = min(minG, g5)
		maxG = max(maxG, g5)
		minB = min(minB, b5)
		maxB = max(maxB, b5)
	}

	if nBins <= maxColours {
		for i := range nBins {
			b := s.bins[i]
			dst = append(dst, color.RGBA{
				R: uint8((b.sr + b.wt/2) / b.wt), //nolint:gosec // Rounded mean of 8-bit values stays in 0..255.
				G: uint8((b.sg + b.wt/2) / b.wt), //nolint:gosec // Rounded mean of 8-bit values stays in 0..255.
				B: uint8((b.sb + b.wt/2) / b.wt), //nolint:gosec // Rounded mean of 8-bit values stays in 0..255.
				A: 0xff,
			})
		}
		return dst
	}

	var boxes [256]mcBox
	boxes[0] = makeMCBox(0, nBins, totalWt, minR, maxR, minG, maxG, minB, maxB)
	count := 1

	for count < maxColours {
		best := 0
		found := false
		var bestScore int64
		for i := range count {
			bx := &boxes[i]
			if bx.hi-bx.lo <= 1 || bx.maxSpan == 0 {
				continue
			}
			score := int64(bx.maxSpan)<<32 | int64(bx.wt)
			if !found || score > bestScore {
				bestScore = score
				best = i
				found = true
			}
		}
		if !found {
			break
		}
		left, right, ok := s.splitBox(boxes[best])
		if !ok {
			boxes[best].maxSpan = 0
			continue
		}
		boxes[best] = left
		boxes[count] = right
		count++
	}

	for i := range count {
		bx := boxes[i]
		var wt, sr, sg, sb int32
		for j := bx.lo; j < bx.hi; j++ {
			b := s.bins[j]
			wt += b.wt
			sr += b.sr
			sg += b.sg
			sb += b.sb
		}
		if wt <= 0 {
			continue
		}
		dst = append(dst, color.RGBA{
			R: uint8((sr + wt/2) / wt), //nolint:gosec // Rounded mean of 8-bit values stays in 0..255.
			G: uint8((sg + wt/2) / wt), //nolint:gosec // Rounded mean of 8-bit values stays in 0..255.
			B: uint8((sb + wt/2) / wt), //nolint:gosec // Rounded mean of 8-bit values stays in 0..255.
			A: 0xff,
		})
	}
	return dst
}

func makeMCBox(lo, hi int, wt int32, minR, maxR, minG, maxG, minB, maxB uint8) mcBox {
	sr := maxR - minR
	sg := maxG - minG
	sb := maxB - minB
	span := sr
	axis := uint8(0)
	if sg > span {
		span = sg
		axis = 1
	}
	if sb > span {
		span = sb
		axis = 2
	}
	return mcBox{
		lo: lo, hi: hi, wt: wt,
		minR: minR, maxR: maxR,
		minG: minG, maxG: maxG,
		minB: minB, maxB: maxB,
		maxSpan: span, axis: axis,
	}
}

func (s *medianCutScratch) splitBox(bx mcBox) (mcBox, mcBox, bool) {
	var hist [32]int32
	bins := s.bins
	var minC, maxC uint8
	switch bx.axis {
	case 0:
		minC, maxC = bx.minR, bx.maxR
		for i := bx.lo; i < bx.hi; i++ {
			hist[bins[i].r5] += bins[i].wt
		}
	case 1:
		minC, maxC = bx.minG, bx.maxG
		for i := bx.lo; i < bx.hi; i++ {
			hist[bins[i].g5] += bins[i].wt
		}
	default:
		minC, maxC = bx.minB, bx.maxB
		for i := bx.lo; i < bx.hi; i++ {
			hist[bins[i].b5] += bins[i].wt
		}
	}
	if minC >= maxC {
		return mcBox{}, mcBox{}, false
	}

	half := bx.wt / 2
	var acc int32
	cut := minC
	for c := minC; c < maxC; c++ {
		acc += hist[c]
		cut = c
		if acc >= half {
			break
		}
	}

	mid := bx.lo
	var lWt, rWt int32
	lMinR, lMinG, lMinB := uint8(31), uint8(31), uint8(31)
	lMaxR, lMaxG, lMaxB := uint8(0), uint8(0), uint8(0)
	rMinR, rMinG, rMinB := uint8(31), uint8(31), uint8(31)
	rMaxR, rMaxG, rMaxB := uint8(0), uint8(0), uint8(0)

	for i := bx.lo; i < bx.hi; i++ {
		b := bins[i]
		var v uint8
		switch bx.axis {
		case 0:
			v = b.r5
		case 1:
			v = b.g5
		default:
			v = b.b5
		}
		if v <= cut {
			bins[i], bins[mid] = bins[mid], b
			mid++
			lWt += b.wt
			lMinR = min(lMinR, b.r5)
			lMaxR = max(lMaxR, b.r5)
			lMinG = min(lMinG, b.g5)
			lMaxG = max(lMaxG, b.g5)
			lMinB = min(lMinB, b.b5)
			lMaxB = max(lMaxB, b.b5)
		} else {
			rWt += b.wt
			rMinR = min(rMinR, b.r5)
			rMaxR = max(rMaxR, b.r5)
			rMinG = min(rMinG, b.g5)
			rMaxG = max(rMaxG, b.g5)
			rMinB = min(rMinB, b.b5)
			rMaxB = max(rMaxB, b.b5)
		}
	}
	if mid == bx.lo || mid == bx.hi {
		return mcBox{}, mcBox{}, false
	}
	return makeMCBox(bx.lo, mid, lWt, lMinR, lMaxR, lMinG, lMaxG, lMinB, lMaxB),
		makeMCBox(mid, bx.hi, rWt, rMinR, rMaxR, rMinG, rMaxG, rMinB, rMaxB),
		true
}
