//go:build arm64

package block

import "image/color"

// useBlockSIMD enables the baseline ARMv8-A NEON sampleRow420 kernels. Tests
// can toggle it to compare NEON output directly against the scalar fallback.
var useBlockSIMD = true

const (
	blockSIMDLumaStep4Chunk = 4
	blockSIMDLumaStep5Chunk = 4
	blockSIMDLumaStep8Chunk = 4
	blockSIMDChromaChunk    = 4
	blockSIMDFinishChunk    = 4
)

//go:noescape
func accumLumaStep4NEON(sumY *uint32, yBase *byte, yStride, yRows, vecW int)

//go:noescape
func accumLumaStep5NEON(sumY *uint32, yBase *byte, yStride, yRows, vecW int)

//go:noescape
func accumLumaStep8NEON(sumY *uint32, yBase *byte, yStride, yRows, vecW int)

//go:noescape
func accumChromaStep4NEON(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)

//go:noescape
func accumChromaStep5NEON(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)

//go:noescape
func accumChromaStep8NEON(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)

//go:noescape
func finishRow420NEON(dst *color.RGBA, sampleRow *byte, sumY, sumCb, sumCr *uint32, inv uint32, vecW int)

func accumLumaStep4SIMD(sumY *uint32, yBase *byte, yStride, yRows, vecW int) {
	accumLumaStep4NEON(sumY, yBase, yStride, yRows, vecW)
}

func accumLumaStep5SIMD(sumY *uint32, yBase *byte, yStride, yRows, vecW int) {
	accumLumaStep5NEON(sumY, yBase, yStride, yRows, vecW)
}

func accumLumaStep8SIMD(sumY *uint32, yBase *byte, yStride, yRows, vecW int) {
	accumLumaStep8NEON(sumY, yBase, yStride, yRows, vecW)
}

func accumChromaStep4SIMD(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int) {
	accumChromaStep4NEON(sumCb, sumCr, cbLine, crLine, yWeight, vecW)
}

func accumChromaStep5SIMD(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int) {
	accumChromaStep5NEON(sumCb, sumCr, cbLine, crLine, yWeight, vecW)
}

func accumChromaStep8SIMD(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int) {
	accumChromaStep8NEON(sumCb, sumCr, cbLine, crLine, yWeight, vecW)
}

func finishRow420SIMD(dst *color.RGBA, sampleRow *byte, sumY, sumCb, sumCr *uint32, inv uint32, vecW int) {
	finishRow420NEON(dst, sampleRow, sumY, sumCb, sumCr, inv, vecW)
}
