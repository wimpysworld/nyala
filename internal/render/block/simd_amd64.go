//go:build amd64

package block

import (
	"image/color"

	"golang.org/x/sys/cpu"
)

// useBlockSIMD guards the AVX2 sampleRow420 kernels at runtime. Tests can
// toggle it to compare SIMD output directly against the scalar fallback.
var useBlockSIMD = cpu.X86.HasAVX2

const (
	blockSIMDLumaStep4Chunk = 8
	blockSIMDLumaStep5Chunk = 8
	blockSIMDLumaStep8Chunk = 4
	blockSIMDChromaChunk    = 8
	blockSIMDFinishChunk    = 8
)

//go:noescape
func accumLumaStep4AVX2(sumY *uint32, yBase *byte, yStride, yRows, vecW int)

//go:noescape
func accumLumaStep5AVX2(sumY *uint32, yBase *byte, yStride, yRows, vecW int)

//go:noescape
func accumLumaStep8AVX2(sumY *uint32, yBase *byte, yStride, yRows, vecW int)

//go:noescape
func accumChromaStep4AVX2(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)

//go:noescape
func accumChromaStep5AVX2(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)

//go:noescape
func accumChromaStep8AVX2(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)

//go:noescape
func finishRow420AVX2(dst *color.RGBA, sampleRow *byte, sumY, sumCb, sumCr *uint32, inv uint32, vecW int)

func accumLumaStep4SIMD(sumY *uint32, yBase *byte, yStride, yRows, vecW int) {
	accumLumaStep4AVX2(sumY, yBase, yStride, yRows, vecW)
}

func accumLumaStep5SIMD(sumY *uint32, yBase *byte, yStride, yRows, vecW int) {
	accumLumaStep5AVX2(sumY, yBase, yStride, yRows, vecW)
}

func accumLumaStep8SIMD(sumY *uint32, yBase *byte, yStride, yRows, vecW int) {
	accumLumaStep8AVX2(sumY, yBase, yStride, yRows, vecW)
}

func accumChromaStep4SIMD(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int) {
	accumChromaStep4AVX2(sumCb, sumCr, cbLine, crLine, yWeight, vecW)
}

func accumChromaStep5SIMD(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int) {
	accumChromaStep5AVX2(sumCb, sumCr, cbLine, crLine, yWeight, vecW)
}

func accumChromaStep8SIMD(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int) {
	accumChromaStep8AVX2(sumCb, sumCr, cbLine, crLine, yWeight, vecW)
}

func finishRow420SIMD(dst *color.RGBA, sampleRow *byte, sumY, sumCb, sumCr *uint32, inv uint32, vecW int) {
	finishRow420AVX2(dst, sampleRow, sumY, sumCb, sumCr, inv, vecW)
}
