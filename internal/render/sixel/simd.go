package sixel

import (
	"encoding/binary"
	"math/bits"
)

func mapYCbCr420PairRowScalar(dst0, dst1, y0, y1, cb, cr, lutTable []uint8, pairs int) {
	for cx := range pairs {
		cb1 := int32(cb[cx]) - 128
		cr1 := int32(cr[cx]) - 128
		rCr := 91881 * cr1
		gCbCr := -22554*cb1 - 46802*cr1
		bCb := 116130 * cb1

		x := cx * 2
		dst0[x] = lutTable[ycbcrLUTKey(y0[x], rCr, gCbCr, bCb)]
		dst0[x+1] = lutTable[ycbcrLUTKey(y0[x+1], rCr, gCbCr, bCb)]
		dst1[x] = lutTable[ycbcrLUTKey(y1[x], rCr, gCbCr, bCb)]
		dst1[x+1] = lutTable[ycbcrLUTKey(y1[x+1], rCr, gCbCr, bCb)]
	}
}

func scanZeroRunScalar(b []byte) int {
	i := 0
	for i+8 <= len(b) {
		w := binary.LittleEndian.Uint64(b[i : i+8])
		if w != 0 {
			return i + bits.TrailingZeros64(w)>>3
		}
		i += 8
	}
	for i < len(b) && b[i] == 0 {
		i++
	}
	return i
}
