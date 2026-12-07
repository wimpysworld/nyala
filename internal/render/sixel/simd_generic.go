//go:build !amd64 && !arm64

package sixel

func mapYCbCr420PairRow(dst0, dst1, y0, y1, cb, cr, lutTable []uint8, pairs int) {
	mapYCbCr420PairRowScalar(dst0, dst1, y0, y1, cb, cr, lutTable, pairs)
}

func scanZeroRun(b []byte) int {
	return scanZeroRunScalar(b)
}
