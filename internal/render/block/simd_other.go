//go:build !amd64 && !arm64

package block

import "image/color"

var useBlockSIMD = false

const (
	blockSIMDLumaStep4Chunk = 1
	blockSIMDLumaStep5Chunk = 1
	blockSIMDLumaStep8Chunk = 1
	blockSIMDChromaChunk    = 1
	blockSIMDFinishChunk    = 1
)

func accumLumaStep4SIMD(*uint32, *byte, int, int, int)                            {}
func accumLumaStep5SIMD(*uint32, *byte, int, int, int)                            {}
func accumLumaStep8SIMD(*uint32, *byte, int, int, int)                            {}
func accumChromaStep4SIMD(*uint32, *uint32, *byte, *byte, uint32, int)            {}
func accumChromaStep5SIMD(*uint32, *uint32, *byte, *byte, uint32, int)            {}
func accumChromaStep8SIMD(*uint32, *uint32, *byte, *byte, uint32, int)            {}
func finishRow420SIMD(*color.RGBA, *byte, *uint32, *uint32, *uint32, uint32, int) {}
