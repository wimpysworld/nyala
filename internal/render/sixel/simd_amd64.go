//go:build amd64

package sixel

import "golang.org/x/sys/cpu"

var useAVX2 = cpu.X86.HasAVX2

//go:noescape
func mapYCbCr420PairRowAVX2(dst0, dst1, y0, y1, cb, cr, lut *uint8, pairs int)

//go:noescape
func scanZeroRunAVX2(p *byte, n int) int

func mapYCbCr420PairRow(dst0, dst1, y0, y1, cb, cr, lutTable []uint8, pairs int) {
	if !useAVX2 || pairs < 4 {
		mapYCbCr420PairRowScalar(dst0, dst1, y0, y1, cb, cr, lutTable, pairs)
		return
	}
	// Bounds proofs for the assembly kernel (processes n*2 pixels per row, n chroma pairs).
	n := pairs &^ 3
	_ = dst0[n*2-1]
	_ = dst1[n*2-1]
	_ = y0[n*2-1]
	_ = y1[n*2-1]
	_ = cb[n-1]
	_ = cr[n-1]
	_ = lutTable[(1<<15)-1]

	mapYCbCr420PairRowAVX2(&dst0[0], &dst1[0], &y0[0], &y1[0], &cb[0], &cr[0], &lutTable[0], n)
	if n < pairs {
		mapYCbCr420PairRowScalar(dst0[n*2:], dst1[n*2:], y0[n*2:], y1[n*2:], cb[n:], cr[n:], lutTable, pairs-n)
	}
}

func scanZeroRun(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	if !useAVX2 || len(b) < 32 {
		return scanZeroRunScalar(b)
	}
	return scanZeroRunAVX2(&b[0], len(b))
}
