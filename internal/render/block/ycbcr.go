package block

import (
	"image"
	"image/color"
)

// ycbcrSampler maps the decoder's full-size native YCbCr planes onto the
// renderer's sub-cell sample grid. Each sample averages its complete source
// region in YCbCr, then converts that one average to RGBA. This produces the
// same samples as materialising an intermediate RGBA image.
type ycbcrSampler struct {
	src           *image.YCbCr
	dstW, dstH    int
	preparedRect  image.Rectangle
	preparedYS    int
	preparedCS    int
	preparedRatio image.YCbCrSubsampleRatio
	preparedDstW  int
	preparedDstH  int
	prepared      bool
	xSpans        []sampleSpan
	ySpans        []sampleSpan
	yRowOffsets   []int
	cRowOffsets   []int
	chromaColumns []int
	xChromaRanges []sampleSpan
	yChromaRanges []sampleSpan
	xChromaGroups []weightedMapping
	yChromaGroups []weightedMapping
	x420Spans     []chromaSpan420
	y420Spans     []chromaSpan420
	fast420       bool
}

type sampleSpan struct {
	start int
	end   int
	size  uint64
}

type weightedMapping struct {
	offset int
	weight uint64
}

type chromaSpan420 struct {
	offset      int
	groups      int
	firstWeight uint64
	lastWeight  uint64
}

// prepare maps every destination sample and source plane coordinate once. The
// resulting slices are immutable until the row-band join completes, so workers
// can share them safely. Reusing a sampler reuses every slice backing array.
func (s *ycbcrSampler) prepare(src *image.YCbCr, dstW, dstH int) {
	s.src, s.dstW, s.dstH = src, dstW, dstH
	if src == nil {
		s.fast420 = false
		s.prepared = false
		return
	}
	b := src.Bounds()
	if s.prepared && s.preparedRect == b &&
		s.preparedYS == src.YStride && s.preparedCS == src.CStride &&
		s.preparedRatio == src.SubsampleRatio &&
		s.preparedDstW == dstW && s.preparedDstH == dstH {
		return
	}
	s.fast420 = false
	sw, sh := b.Dx(), b.Dy()
	s.xSpans = reuseSlice(s.xSpans, dstW)
	s.ySpans = reuseSlice(s.ySpans, dstH)
	for dx := range dstW {
		s.xSpans[dx] = scaledSampleSpan(dx, sw, dstW)
	}
	for dy := range dstH {
		s.ySpans[dy] = scaledSampleSpan(dy, sh, dstH)
	}

	ratH, ratV := ycbcrSubsampleShift(src.SubsampleRatio)
	minXc := b.Min.X / ratH
	minYc := b.Min.Y / ratV
	s.chromaColumns = reuseSlice(s.chromaColumns, sw)
	for px := range sw {
		s.chromaColumns[px] = (b.Min.X+px)/ratH - minXc
	}
	s.yRowOffsets = reuseSlice(s.yRowOffsets, sh)
	s.cRowOffsets = reuseSlice(s.cRowOffsets, sh)
	for py := range sh {
		s.yRowOffsets[py] = py * src.YStride
		s.cRowOffsets[py] = ((b.Min.Y+py)/ratV - minYc) * src.CStride
	}
	s.xChromaRanges, s.xChromaGroups = prepareWeightedMappings(
		s.xSpans,
		s.chromaColumns,
		s.xChromaRanges,
		s.xChromaGroups,
	)
	s.yChromaRanges, s.yChromaGroups = prepareWeightedMappings(
		s.ySpans,
		s.cRowOffsets,
		s.yChromaRanges,
		s.yChromaGroups,
	)
	if src.SubsampleRatio == image.YCbCrSubsampleRatio420 && dstW <= sw && dstH <= sh {
		s.x420Spans, s.fast420 = prepare420Spans(
			s.xChromaRanges,
			s.xChromaGroups,
			1,
			s.x420Spans,
		)
		if s.fast420 {
			s.y420Spans, s.fast420 = prepare420Spans(
				s.yChromaRanges,
				s.yChromaGroups,
				src.CStride,
				s.y420Spans,
			)
		}
	}
	s.preparedRect = b
	s.preparedYS = src.YStride
	s.preparedCS = src.CStride
	s.preparedRatio = src.SubsampleRatio
	s.preparedDstW = dstW
	s.preparedDstH = dstH
	s.prepared = true
}

func reuseSlice[T any](buf []T, n int) []T {
	if cap(buf) < n {
		return make([]T, n)
	}
	return buf[:n]
}

func scaledSampleSpan(dst, srcSize, dstSize int) sampleSpan {
	start := dst * srcSize / dstSize
	end := (dst + 1) * srcSize / dstSize
	if end <= start {
		end = start + 1
	}
	return sampleSpan{start: start, end: end}
}

// prepareWeightedMappings clips equal adjacent plane mappings to each sample
// span. A group weight is the exact number of luma pixels represented by one
// chroma coordinate along that axis. It also records each span's luma size
// without an integer-width conversion in the hot path.
func prepareWeightedMappings(
	spans []sampleSpan,
	mappings []int,
	ranges []sampleSpan,
	groups []weightedMapping,
) ([]sampleSpan, []weightedMapping) {
	ranges = reuseSlice(ranges, len(spans))
	groups = groups[:0]
	for i := range spans {
		span := &spans[i]
		start := len(groups)
		span.size = 0
		if span.start < 0 || span.start >= len(mappings) || span.end <= span.start {
			ranges[i] = sampleSpan{start: start, end: start}
			continue
		}
		end := min(span.end, len(mappings))
		current := weightedMapping{offset: mappings[span.start], weight: 1}
		span.size++
		for pos := span.start + 1; pos < end; pos++ {
			span.size++
			if mappings[pos] == current.offset {
				current.weight++
				continue
			}
			groups = append(groups, current)
			current = weightedMapping{offset: mappings[pos], weight: 1}
		}
		groups = append(groups, current)
		ranges[i] = sampleSpan{start: start, end: len(groups)}
	}
	return ranges, groups
}

// prepare420Spans condenses the common 4:2:0 mapping into contiguous plane
// spans. Crops that cross a negative odd coordinate can produce a three-pixel
// chroma run under Go's signed division rules; those retain the generic path.
func prepare420Spans(
	ranges []sampleSpan,
	groups []weightedMapping,
	step int,
	spans []chromaSpan420,
) ([]chromaSpan420, bool) {
	spans = reuseSlice(spans, len(ranges))
	for i, r := range ranges {
		mapping := groups[r.start:r.end]
		if len(mapping) == 0 || mapping[0].weight > 2 {
			return spans, false
		}
		for j := 1; j < len(mapping); j++ {
			if mapping[j].offset != mapping[j-1].offset+step || mapping[j].weight > 2 {
				return spans, false
			}
		}
		spans[i] = chromaSpan420{
			offset:      mapping[0].offset,
			groups:      len(mapping),
			firstWeight: mapping[0].weight,
			lastWeight:  mapping[len(mapping)-1].weight,
		}
	}
	return spans, true
}

// pixelAt returns one opaque RGB sub-cell sample. Coordinates outside the
// destination grid read as black, matching the RGBA block pixel helper.
func (s *ycbcrSampler) pixelAt(dx, dy int) (r, g, b uint8) {
	if s == nil || s.src == nil || s.dstW <= 0 || s.dstH <= 0 ||
		dx < 0 || dy < 0 || dx >= s.dstW || dy >= s.dstH ||
		len(s.yRowOffsets) == 0 || len(s.chromaColumns) == 0 {
		return 0, 0, 0
	}

	xSpan := s.xSpans[dx]
	ySpan := s.ySpans[dy]
	n := xSpan.size * ySpan.size
	if n == 0 {
		return 0, 0, 0
	}
	if s.fast420 && n <= 1<<24 {
		return s.pixelAt420(dx, dy, n)
	}
	var sumY uint64
	for py := ySpan.start; py < ySpan.end; py++ {
		yStart := s.yRowOffsets[py] + xSpan.start
		for _, value := range s.src.Y[yStart : yStart+xSpan.end-xSpan.start] {
			sumY += uint64(value)
		}
	}

	xRange := s.xChromaRanges[dx]
	yRange := s.yChromaRanges[dy]
	xGroups := s.xChromaGroups[xRange.start:xRange.end]
	yGroups := s.yChromaGroups[yRange.start:yRange.end]
	var sumCb, sumCr uint64
	for _, yGroup := range yGroups {
		for _, xGroup := range xGroups {
			weight := xGroup.weight * yGroup.weight
			offset := yGroup.offset + xGroup.offset
			sumCb += uint64(s.src.Cb[offset]) * weight
			sumCr += uint64(s.src.Cr[offset]) * weight
		}
	}
	y := byte(sumY / n & 0xff)
	cb := byte(sumCb / n & 0xff)
	cr := byte(sumCr / n & 0xff)
	return color.YCbCrToRGB(y, cb, cr)
}

func (s *ycbcrSampler) pixelAt420(dx, dy int, n uint64) (r, g, b uint8) {
	xLuma := s.xSpans[dx]
	yLuma := s.ySpans[dy]
	yPix := s.src.Y
	yStride := s.src.YStride
	xStart := xLuma.start
	w := xLuma.end - xStart
	var sumY uint32
	off := yLuma.start*yStride + xStart
	for py := yLuma.start; py < yLuma.end; py++ {
		row := yPix[off : off+w : off+w]
		var i int
		for ; i+4 <= w; i += 4 {
			sumY += uint32(row[i]) + uint32(row[i+1]) + uint32(row[i+2]) + uint32(row[i+3])
		}
		for ; i < w; i++ {
			sumY += uint32(row[i])
		}
		off += yStride
	}

	xSpan := s.x420Spans[dx]
	ySpan := s.y420Spans[dy]
	cbPix := s.src.Cb
	crPix := s.src.Cr
	cStride := s.src.CStride
	xGroups := xSpan.groups
	firstXW := uint32(xSpan.firstWeight) //nolint:gosec // 4:2:0 edge weight is 1 or 2
	lastXW := uint32(xSpan.lastWeight)   //nolint:gosec // 4:2:0 edge weight is 1 or 2
	var sumCb, sumCr uint32
	cOff := ySpan.offset + xSpan.offset
	lastYRow := ySpan.groups - 1
	for row := range ySpan.groups {
		yWeight := uint32(2)
		if row == 0 {
			yWeight = uint32(ySpan.firstWeight) //nolint:gosec // 4:2:0 edge weight is 1 or 2
		}
		if row == lastYRow {
			yWeight = uint32(ySpan.lastWeight) //nolint:gosec // 4:2:0 edge weight is 1 or 2
		}

		if xGroups == 1 {
			wgt := firstXW * yWeight
			sumCb += uint32(cbPix[cOff]) * wgt
			sumCr += uint32(crPix[cOff]) * wgt
			cOff += cStride
			continue
		}

		cbRow := cbPix[cOff : cOff+xGroups : cOff+xGroups]
		crRow := crPix[cOff : cOff+xGroups : cOff+xGroups]
		rowCb := uint32(cbRow[0])*firstXW + uint32(cbRow[xGroups-1])*lastXW
		rowCr := uint32(crRow[0])*firstXW + uint32(crRow[xGroups-1])*lastXW
		for col := 1; col < xGroups-1; col++ {
			rowCb += uint32(cbRow[col]) << 1
			rowCr += uint32(crRow[col]) << 1
		}
		sumCb += rowCb * yWeight
		sumCr += rowCr * yWeight
		cOff += cStride
	}

	n32 := uint32(n)        //nolint:gosec // bounded by uint32 sum guard above
	y := byte(sumY / n32)   //nolint:gosec // mean of uint8 stays in 0..255
	cb := byte(sumCb / n32) //nolint:gosec // mean of uint8 stays in 0..255
	cr := byte(sumCr / n32) //nolint:gosec // mean of uint8 stays in 0..255
	return color.YCbCrToRGB(y, cb, cr)
}

func ycbcrSubsampleShift(r image.YCbCrSubsampleRatio) (h, v int) {
	switch r {
	case image.YCbCrSubsampleRatio420:
		return 2, 2
	case image.YCbCrSubsampleRatio422:
		return 2, 1
	case image.YCbCrSubsampleRatio440:
		return 1, 2
	case image.YCbCrSubsampleRatio411:
		return 4, 1
	case image.YCbCrSubsampleRatio410:
		return 4, 2
	default:
		return 1, 1
	}
}

func (br *Renderer) ycbcrSampleSize() (width, height int) {
	switch br.Scheme {
	case SchemeSextant:
		return br.Cols * sextCellPxW, br.Rows * sextCellPxH
	default:
		return br.Cols * cellPxW, br.Rows * cellPxH
	}
}

func (br *Renderer) composeYCbCrRows(g *Grid, src *ycbcrSampler, sample *image.RGBA, row0, row1 int) {
	switch br.Scheme {
	case SchemeSextant:
		composeYCbCrSextantRows(g, src, sample, row0, row1)
	default:
		composeYCbCrQuadrantRows(g, src, sample, row0, row1)
	}
}

// maxStackRowWidth bounds the stack-allocated row accumulators in the fast
// scanline YCbCr sampler. It covers terminal widths up to 512 columns (1024
// sub-cells, including ultrawide 3440x1440 and 4K grids) with zero heap
// allocation; wider grids fall back cleanly.
const maxStackRowWidth = 1024

func composeYCbCrQuadrantRows(g *Grid, src *ycbcrSampler, sample *image.RGBA, row0, row1 int) {
	if src.canSampleRow420(g.Cols*cellPxW, g.Rows*cellPxH) {
		var r0, r1, r2, r3 [maxStackRowWidth]color.RGBA
		var sumY, sumCb, sumCr [maxStackRowWidth]uint32
		dstW := src.dstW
		sY, sCb, sCr := sumY[:dstW], sumCb[:dstW], sumCr[:dstW]
		for row := row0; row < row1; row++ {
			y0 := row * cellPxH
			src.sampleRow420(r0[:dstW], sample, y0, sY, sCb, sCr)
			src.sampleRow420(r1[:dstW], sample, y0+1, sY, sCb, sCr)
			src.sampleRow420(r2[:dstW], sample, y0+2, sY, sCb, sCr)
			src.sampleRow420(r3[:dstW], sample, y0+3, sY, sCb, sCr)
			base := row * g.Cols
			cells := g.Cells[base : base+g.Cols : base+g.Cols]
			for col := range g.Cols {
				x0 := col * cellPxW
				x := avgPairRGBA(r0[x0], r1[x0])
				y := avgPairRGBA(r0[x0+1], r1[x0+1])
				z := avgPairRGBA(r2[x0], r3[x0])
				w := avgPairRGBA(r2[x0+1], r3[x0+1])
				glyph, fg, bg := binarizeQuadrant(x, y, z, w)
				cells[col] = Cell{Glyph: glyph, FG: fg, BG: bg}
			}
		}
		return
	}
	for row := row0; row < row1; row++ {
		y0 := row * cellPxH
		for col := range g.Cols {
			x0 := col * cellPxW
			x := sampledColour(src, sample, x0, y0, 2)
			y := sampledColour(src, sample, x0+1, y0, 2)
			z := sampledColour(src, sample, x0, y0+2, 2)
			w := sampledColour(src, sample, x0+1, y0+2, 2)
			glyph, fg, bg := binarizeQuadrant(x, y, z, w)
			*g.At(col, row) = Cell{Glyph: glyph, FG: fg, BG: bg}
		}
	}
}

func composeYCbCrSextantRows(g *Grid, src *ycbcrSampler, sample *image.RGBA, row0, row1 int) {
	if src.canSampleRow420(g.Cols*sextCellPxW, g.Rows*sextCellPxH) {
		var r0, r1, r2 [maxStackRowWidth]color.RGBA
		var sumY, sumCb, sumCr [maxStackRowWidth]uint32
		dstW := src.dstW
		sY, sCb, sCr := sumY[:dstW], sumCb[:dstW], sumCr[:dstW]
		for row := row0; row < row1; row++ {
			y0 := row * sextCellPxH
			src.sampleRow420(r0[:dstW], sample, y0, sY, sCb, sCr)
			src.sampleRow420(r1[:dstW], sample, y0+1, sY, sCb, sCr)
			src.sampleRow420(r2[:dstW], sample, y0+2, sY, sCb, sCr)
			base := row * g.Cols
			cells := g.Cells[base : base+g.Cols : base+g.Cols]
			for col := range g.Cols {
				x0 := col * sextCellPxW
				glyph, fg, bg := binarizeSextant(
					r0[x0], r0[x0+1],
					r1[x0], r1[x0+1],
					r2[x0], r2[x0+1],
				)
				cells[col] = Cell{Glyph: glyph, FG: fg, BG: bg}
			}
		}
		return
	}
	for row := row0; row < row1; row++ {
		y0 := row * sextCellPxH
		for col := range g.Cols {
			x0 := col * sextCellPxW
			tl := sampledColour(src, sample, x0, y0, 1)
			tr := sampledColour(src, sample, x0+1, y0, 1)
			ml := sampledColour(src, sample, x0, y0+1, 1)
			mr := sampledColour(src, sample, x0+1, y0+1, 1)
			bl := sampledColour(src, sample, x0, y0+2, 1)
			botRight := sampledColour(src, sample, x0+1, y0+2, 1)
			glyph, fg, bg := binarizeSextant(tl, tr, ml, mr, bl, botRight)
			*g.At(col, row) = Cell{Glyph: glyph, FG: fg, BG: bg}
		}
	}
}

func avgPairRGBA(a, b color.RGBA) color.RGBA {
	return color.RGBA{
		R: uint8((uint16(a.R) + uint16(b.R)) >> 1), //nolint:gosec // average of two uint8 values stays in 0..255
		G: uint8((uint16(a.G) + uint16(b.G)) >> 1), //nolint:gosec // average of two uint8 values stays in 0..255
		B: uint8((uint16(a.B) + uint16(b.B)) >> 1), //nolint:gosec // average of two uint8 values stays in 0..255
		A: 0xff,
	}
}

func (s *ycbcrSampler) canSampleRow420(wantW, wantH int) bool {
	if !s.fast420 || s.src == nil || s.dstW != wantW || s.dstH != wantH ||
		wantW <= 0 || wantW > maxStackRowWidth || wantH <= 0 ||
		len(s.yRowOffsets) == 0 || len(s.chromaColumns) == 0 {
		return false
	}
	maxX := (s.src.Rect.Dx() + wantW - 1) / wantW
	maxY := (s.src.Rect.Dy() + wantH - 1) / wantH
	return maxX <= (1<<24)/max(maxY, 1)
}

// sampleRow420 computes one full sub-cell row dy in sequential scanline order
// over the source Y, Cb, and Cr planes using caller-provided dstW-length
// accumulator scratch slices so narrow grids zero only dstW entries per row.
// Output is bit-exact with calling pixelAt420 across dx in [0, dstW).
func (s *ycbcrSampler) sampleRow420(dst []color.RGBA, sample *image.RGBA, dy int, sY, sCb, sCr []uint32) {
	dstW := s.dstW
	yLuma := s.ySpans[dy]
	ySize := yLuma.size
	if ySize == 0 {
		clear(dst)
		return
	}

	sY = sY[:dstW]
	sCb = sCb[:dstW]
	sCr = sCr[:dstW]
	clear(sY)
	clear(sCb)
	clear(sCr)

	yPix := s.src.Y
	yStride := s.src.YStride
	xSpans := s.xSpans[:dstW]
	sw := s.src.Rect.Dx()
	uniformStep := 0
	if sw%dstW == 0 {
		step := sw / dstW
		uniformStep = step
		yRows := yLuma.end - yLuma.start
		switch step {
		case 5:
			dxStart := 0
			if useBlockSIMD {
				vecW := dstW &^ (blockSIMDLumaStep5Chunk - 1)
				if vecW > 0 {
					accumLumaStep5SIMD(&sY[0], &yPix[yLuma.start*yStride], yStride, yRows, vecW)
					dxStart = vecW
				}
			}
			if dxStart < dstW {
				for py := yLuma.start; py < yLuma.end; py++ {
					row := yPix[py*yStride : py*yStride+sw : py*yStride+sw]
					p := dxStart * 5
					for dx := dxStart; dx < dstW; dx++ {
						sY[dx] += uint32(row[p]) + uint32(row[p+1]) + uint32(row[p+2]) + uint32(row[p+3]) + uint32(row[p+4])
						p += 5
					}
				}
			}
		case 4:
			dxStart := 0
			if useBlockSIMD {
				vecW := dstW &^ (blockSIMDLumaStep4Chunk - 1)
				if vecW > 0 {
					accumLumaStep4SIMD(&sY[0], &yPix[yLuma.start*yStride], yStride, yRows, vecW)
					dxStart = vecW
				}
			}
			if dxStart < dstW {
				for py := yLuma.start; py < yLuma.end; py++ {
					row := yPix[py*yStride : py*yStride+sw : py*yStride+sw]
					p := dxStart * 4
					for dx := dxStart; dx < dstW; dx++ {
						sY[dx] += uint32(row[p]) + uint32(row[p+1]) + uint32(row[p+2]) + uint32(row[p+3])
						p += 4
					}
				}
			}
		case 8:
			dxStart := 0
			if useBlockSIMD {
				vecW := dstW &^ (blockSIMDLumaStep8Chunk - 1)
				if vecW > 0 {
					accumLumaStep8SIMD(&sY[0], &yPix[yLuma.start*yStride], yStride, yRows, vecW)
					dxStart = vecW
				}
			}
			if dxStart < dstW {
				for py := yLuma.start; py < yLuma.end; py++ {
					row := yPix[py*yStride : py*yStride+sw : py*yStride+sw]
					p := dxStart * 8
					for dx := dxStart; dx < dstW; dx++ {
						sY[dx] += uint32(row[p]) + uint32(row[p+1]) + uint32(row[p+2]) + uint32(row[p+3]) +
							uint32(row[p+4]) + uint32(row[p+5]) + uint32(row[p+6]) + uint32(row[p+7])
						p += 8
					}
				}
			}
		default:
			for py := yLuma.start; py < yLuma.end; py++ {
				row := yPix[py*yStride : py*yStride+sw : py*yStride+sw]
				p := 0
				for dx := range dstW {
					var acc uint32
					for range step {
						acc += uint32(row[p])
						p++
					}
					sY[dx] += acc
				}
			}
		}
	} else {
		for py := yLuma.start; py < yLuma.end; py++ {
			row := yPix[py*yStride : py*yStride+sw : py*yStride+sw]
			for dx, xl := range xSpans {
				var acc uint32
				for p := xl.start; p < xl.end; p++ {
					acc += uint32(row[p])
				}
				sY[dx] += acc
			}
		}
	}

	ySpan := s.y420Spans[dy]
	x420 := s.x420Spans[:dstW]
	cbPix := s.src.Cb
	crPix := s.src.Cr
	cStride := s.src.CStride
	lastYRow := ySpan.groups - 1
	simdChromaEvenOrigin := useBlockSIMD && s.src.Rect.Min.X >= 0 && s.src.Rect.Min.X%2 == 0
	for r := range ySpan.groups {
		yWeight := uint32(2)
		if r == 0 {
			yWeight = uint32(ySpan.firstWeight) //nolint:gosec // 4:2:0 weight is 1 or 2
		}
		if r == lastYRow {
			yWeight = uint32(ySpan.lastWeight) //nolint:gosec // 4:2:0 weight is 1 or 2
		}
		rowOff := ySpan.offset + r*cStride
		cbLine := cbPix[rowOff:]
		crLine := crPix[rowOff:]
		dxStart := 0
		if simdChromaEvenOrigin && (uniformStep == 4 || uniformStep == 5 || uniformStep == 8) {
			vecW := dstW &^ (blockSIMDChromaChunk - 1)
			if vecW > 0 {
				off0 := x420[0].offset
				switch uniformStep {
				case 5:
					accumChromaStep5SIMD(&sCb[0], &sCr[0], &cbLine[off0], &crLine[off0], yWeight, vecW)
				case 4:
					accumChromaStep4SIMD(&sCb[0], &sCr[0], &cbLine[off0], &crLine[off0], yWeight, vecW)
				case 8:
					accumChromaStep8SIMD(&sCb[0], &sCr[0], &cbLine[off0], &crLine[off0], yWeight, vecW)
				}
				dxStart = vecW
			}
		}
		for dx := dxStart; dx < dstW; dx++ {
			xs := x420[dx]
			off := xs.offset
			switch xs.groups {
			case 1:
				wgt := uint32(xs.firstWeight) * yWeight //nolint:gosec // 4:2:0 weight is 1 or 2
				sCb[dx] += uint32(cbLine[off]) * wgt
				sCr[dx] += uint32(crLine[off]) * wgt
			case 2:
				fw := uint32(xs.firstWeight) //nolint:gosec // 4:2:0 weight is 1 or 2
				lw := uint32(xs.lastWeight)  //nolint:gosec // 4:2:0 weight is 1 or 2
				cb := cbLine[off : off+2 : off+2]
				cr := crLine[off : off+2 : off+2]
				sCb[dx] += (uint32(cb[0])*fw + uint32(cb[1])*lw) * yWeight
				sCr[dx] += (uint32(cr[0])*fw + uint32(cr[1])*lw) * yWeight
			case 3:
				fw := uint32(xs.firstWeight) //nolint:gosec // 4:2:0 weight is 1 or 2
				lw := uint32(xs.lastWeight)  //nolint:gosec // 4:2:0 weight is 1 or 2
				cb := cbLine[off : off+3 : off+3]
				cr := crLine[off : off+3 : off+3]
				sCb[dx] += (uint32(cb[0])*fw + uint32(cb[1])<<1 + uint32(cb[2])*lw) * yWeight
				sCr[dx] += (uint32(cr[0])*fw + uint32(cr[1])<<1 + uint32(cr[2])*lw) * yWeight
			default:
				fw := uint32(xs.firstWeight) //nolint:gosec // 4:2:0 weight is 1 or 2
				lw := uint32(xs.lastWeight)  //nolint:gosec // 4:2:0 weight is 1 or 2
				rcb := uint32(cbLine[off])*fw + uint32(cbLine[off+xs.groups-1])*lw
				rcr := uint32(crLine[off])*fw + uint32(crLine[off+xs.groups-1])*lw
				for c := 1; c < xs.groups-1; c++ {
					rcb += uint32(cbLine[off+c]) << 1
					rcr += uint32(crLine[off+c]) << 1
				}
				sCb[dx] += rcb * yWeight
				sCr[dx] += rcr * yWeight
			}
		}
	}

	var lastN uint64
	var inv uint64
	var sampleRow []byte
	if sample != nil {
		off := dy * sample.Stride
		sampleRow = sample.Pix[off : off+dstW*4 : off+dstW*4]
	}
	dxStart := 0
	if useBlockSIMD && uniformStep > 0 {
		n := uint64(uniformStep) * ySize //nolint:gosec // uniformStep is positive
		if n >= 2 && n <= 4096 {
			vecW := dstW &^ (blockSIMDFinishChunk - 1)
			if vecW > 0 {
				inv32 := uint32(((1 << 32) + n - 1) / n) //nolint:gosec // n >= 2 guarantees inv <= 0x80000000
				var samplePtr *byte
				if sampleRow != nil {
					samplePtr = &sampleRow[0]
				}
				finishRow420SIMD(&dst[0], samplePtr, &sY[0], &sCb[0], &sCr[0], inv32, vecW)
				dxStart = vecW
			}
		}
	}
	for dx := dxStart; dx < dstW; dx++ {
		xl := xSpans[dx]
		n := xl.size * ySize
		if n == 0 {
			dst[dx] = color.RGBA{A: 0xff}
			if sampleRow != nil {
				p := dx * 4
				sampleRow[p], sampleRow[p+1], sampleRow[p+2], sampleRow[p+3] = 0, 0, 0, 0xff
			}
			continue
		}
		var yv, cbv, crv uint8
		if n <= 4096 {
			if n != lastN {
				lastN = n
				inv = ((1 << 32) + n - 1) / n
			}
			yv = uint8((uint64(sY[dx]) * inv) >> 32)   //nolint:gosec // mean of uint8 stays in 0..255
			cbv = uint8((uint64(sCb[dx]) * inv) >> 32) //nolint:gosec // mean of uint8 stays in 0..255
			crv = uint8((uint64(sCr[dx]) * inv) >> 32) //nolint:gosec // mean of uint8 stays in 0..255
		} else {
			n32 := uint32(n)           //nolint:gosec // guarded by 4:2:0 image bounds
			yv = uint8(sY[dx] / n32)   //nolint:gosec // mean of uint8 stays in 0..255
			cbv = uint8(sCb[dx] / n32) //nolint:gosec // mean of uint8 stays in 0..255
			crv = uint8(sCr[dx] / n32) //nolint:gosec // mean of uint8 stays in 0..255
		}
		r, g, b := ycbcrToRGBInline(yv, cbv, crv)
		dst[dx] = color.RGBA{R: r, G: g, B: b, A: 0xff}
		if sampleRow != nil {
			p := dx * 4
			sampleRow[p] = r
			sampleRow[p+1] = g
			sampleRow[p+2] = b
			sampleRow[p+3] = 0xff
		}
	}
}

// ycbcrToRGBInline mirrors image/color.YCbCrToRGB bit-for-bit so the scanline
// loop avoids an out-of-line call per sub-cell.
func ycbcrToRGBInline(y, cb, cr uint8) (uint8, uint8, uint8) {
	yy1 := int32(y) * 0x10101
	cb1 := int32(cb) - 128
	cr1 := int32(cr) - 128

	r := min(max((yy1+91881*cr1)>>16, 0), 255)
	g := min(max((yy1-22554*cb1-46802*cr1)>>16, 0), 255)
	b := min(max((yy1+116130*cb1)>>16, 0), 255)

	return uint8(r), uint8(g), uint8(b) //nolint:gosec // clamped to 0..255
}

func sampledColour(src *ycbcrSampler, sample *image.RGBA, x, y, rows int) color.RGBA {
	if rows == 1 {
		r, g, b := src.pixelAt(x, y)
		if sample != nil {
			i := y*sample.Stride + x*4
			sample.Pix[i] = r
			sample.Pix[i+1] = g
			sample.Pix[i+2] = b
			sample.Pix[i+3] = 0xff
		}
		return color.RGBA{R: r, G: g, B: b, A: 0xff}
	}
	r0, g0, b0 := src.pixelAt(x, y)
	r1, g1, b1 := src.pixelAt(x, y+1)
	if sample != nil {
		i0 := y*sample.Stride + x*4
		sample.Pix[i0] = r0
		sample.Pix[i0+1] = g0
		sample.Pix[i0+2] = b0
		sample.Pix[i0+3] = 0xff
		i1 := i0 + sample.Stride
		sample.Pix[i1] = r1
		sample.Pix[i1+1] = g1
		sample.Pix[i1+2] = b1
		sample.Pix[i1+3] = 0xff
	}
	return color.RGBA{
		R: uint8((uint16(r0) + uint16(r1)) >> 1), //nolint:gosec // mean of two uint8 values stays in 0..255
		G: uint8((uint16(g0) + uint16(g1)) >> 1), //nolint:gosec // mean of two uint8 values stays in 0..255
		B: uint8((uint16(b0) + uint16(b1)) >> 1), //nolint:gosec // mean of two uint8 values stays in 0..255
		A: 0xff,
	}
}
