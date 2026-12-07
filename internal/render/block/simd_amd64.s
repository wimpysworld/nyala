//go:build amd64

#include "textflag.h"

// Strict VEX-only AVX2 constants (never emit EVEX 0x62 instructions).
DATA blkOnesB<>+0(SB)/8, $0x0101010101010101
DATA blkOnesB<>+8(SB)/8, $0x0101010101010101
DATA blkOnesB<>+16(SB)/8, $0x0101010101010101
DATA blkOnesB<>+24(SB)/8, $0x0101010101010101
GLOBL blkOnesB<>(SB), RODATA|NOPTR, $32

DATA blkOnesW<>+0(SB)/8, $0x0001000100010001
DATA blkOnesW<>+8(SB)/8, $0x0001000100010001
DATA blkOnesW<>+16(SB)/8, $0x0001000100010001
DATA blkOnesW<>+24(SB)/8, $0x0001000100010001
GLOBL blkOnesW<>(SB), RODATA|NOPTR, $32

// Step-5 luma shuffle masks (replicated across both 128-bit lanes).
// Lane input A = b[0..15], input B = b[4..19].
// Group 0..2 four-byte runs come from A: [0,1,2,3], [5,6,7,8], [10,11,12,13].
DATA blkShuf5A<>+0(SB)/8, $0x0807060503020100
DATA blkShuf5A<>+8(SB)/8, $0x808080800d0c0b0a
DATA blkShuf5A<>+16(SB)/8, $0x0807060503020100
DATA blkShuf5A<>+24(SB)/8, $0x808080800d0c0b0a
GLOBL blkShuf5A<>(SB), RODATA|NOPTR, $32

// Group 3 four-byte run comes from B (offset +4): [11,12,13,14] = b[15..18].
DATA blkShuf5B<>+0(SB)/8, $0x8080808080808080
DATA blkShuf5B<>+8(SB)/8, $0x0e0d0c0b80808080
DATA blkShuf5B<>+16(SB)/8, $0x8080808080808080
DATA blkShuf5B<>+24(SB)/8, $0x0e0d0c0b80808080
GLOBL blkShuf5B<>(SB), RODATA|NOPTR, $32

// 5th bytes of groups 0..2 from A as uint32 lanes: [4, 9, 14, 0].
DATA blkShuf5C<>+0(SB)/8, $0x8080800980808004
DATA blkShuf5C<>+8(SB)/8, $0x808080808080800e
DATA blkShuf5C<>+16(SB)/8, $0x8080800980808004
DATA blkShuf5C<>+24(SB)/8, $0x808080808080800e
GLOBL blkShuf5C<>(SB), RODATA|NOPTR, $32

// 5th byte of group 3 from B as uint32 lane 3: [0, 0, 0, 15] = b[19].
DATA blkShuf5D<>+0(SB)/8, $0x8080808080808080
DATA blkShuf5D<>+8(SB)/8, $0x8080800f80808080
DATA blkShuf5D<>+16(SB)/8, $0x8080808080808080
DATA blkShuf5D<>+24(SB)/8, $0x8080800f80808080
GLOBL blkShuf5D<>(SB), RODATA|NOPTR, $32

// Step-8 pack indices for VPERMD after VPSADBW: lanes [0, 2, 4, 6, ...].
DATA blkPack8<>+0(SB)/4, $0
DATA blkPack8<>+4(SB)/4, $2
DATA blkPack8<>+8(SB)/4, $4
DATA blkPack8<>+12(SB)/4, $6
DATA blkPack8<>+16(SB)/4, $0
DATA blkPack8<>+20(SB)/4, $0
DATA blkPack8<>+24(SB)/4, $0
DATA blkPack8<>+28(SB)/4, $0
GLOBL blkPack8<>(SB), RODATA|NOPTR, $32

// Step-5 chroma shuffle masks:
// Lane 0 reads c[0..15] -> triples [0,1,2,0], [2,3,4,0], [5,6,7,0], [7,8,9,0].
// Lane 1 reads c[4..19] -> triples [6,7,8,0], [8,9,10,0], [11,12,13,0], [13,14,15,0].
DATA blkChroma5Shuf<>+0(SB)/8, $0x8004030280020100
DATA blkChroma5Shuf<>+8(SB)/8, $0x8009080780070605
DATA blkChroma5Shuf<>+16(SB)/8, $0x800a090880080706
DATA blkChroma5Shuf<>+24(SB)/8, $0x800f0e0d800d0c0b
GLOBL blkChroma5Shuf<>(SB), RODATA|NOPTR, $32

// Step-5 chroma weights per 4-byte slot: [2,2,1,0], [1,2,2,0] repeated.
DATA blkChroma5Wgt<>+0(SB)/8, $0x0002020100010202
DATA blkChroma5Wgt<>+8(SB)/8, $0x0002020100010202
DATA blkChroma5Wgt<>+16(SB)/8, $0x0002020100010202
DATA blkChroma5Wgt<>+24(SB)/8, $0x0002020100010202
GLOBL blkChroma5Wgt<>(SB), RODATA|NOPTR, $32

// YCbCr->RGBA conversion constants (matching color.YCbCrToRGB bit-for-bit).
DATA blk128<>+0(SB)/4, $128
GLOBL blk128<>(SB), RODATA|NOPTR, $4

DATA blk255<>+0(SB)/4, $255
GLOBL blk255<>(SB), RODATA|NOPTR, $4

DATA blk0x10101<>+0(SB)/4, $0x10101
GLOBL blk0x10101<>(SB), RODATA|NOPTR, $4

DATA blk91881<>+0(SB)/4, $91881
GLOBL blk91881<>(SB), RODATA|NOPTR, $4

DATA blkNeg22554<>+0(SB)/4, $-22554
GLOBL blkNeg22554<>(SB), RODATA|NOPTR, $4

DATA blkNeg46802<>+0(SB)/4, $-46802
GLOBL blkNeg46802<>(SB), RODATA|NOPTR, $4

DATA blk116130<>+0(SB)/4, $116130
GLOBL blk116130<>(SB), RODATA|NOPTR, $4

DATA blkAlpha<>+0(SB)/4, $0xff000000
GLOBL blkAlpha<>(SB), RODATA|NOPTR, $4

// func accumLumaStep4AVX2(sumY *uint32, yBase *byte, yStride, yRows, vecW int)
TEXT ·accumLumaStep4AVX2(SB), NOSPLIT, $0-40
	MOVQ sumY+0(FP), DI
	MOVQ yBase+8(FP), SI
	MOVQ yStride+16(FP), R8
	MOVQ yRows+24(FP), R9
	MOVQ vecW+32(FP), R10

	VMOVDQU blkOnesB<>(SB), Y14
	VMOVDQU blkOnesW<>(SB), Y13

row4:
	MOVQ DI, R11
	MOVQ SI, R12
	MOVQ R10, CX

col4:
	VMOVDQU    (R12), Y0
	VPMADDUBSW Y14, Y0, Y0
	VPMADDWD   Y13, Y0, Y0
	VPADDD     (R11), Y0, Y0
	VMOVDQU    Y0, (R11)
	ADDQ       $32, R12
	ADDQ       $32, R11
	SUBQ       $8, CX
	JNZ        col4

	ADDQ R8, SI
	DECQ R9
	JNZ  row4

	VZEROUPPER
	RET

// func accumLumaStep5AVX2(sumY *uint32, yBase *byte, yStride, yRows, vecW int)
TEXT ·accumLumaStep5AVX2(SB), NOSPLIT, $0-40
	MOVQ sumY+0(FP), DI
	MOVQ yBase+8(FP), SI
	MOVQ yStride+16(FP), R8
	MOVQ yRows+24(FP), R9
	MOVQ vecW+32(FP), R10

	VMOVDQU blkOnesB<>(SB), Y14
	VMOVDQU blkOnesW<>(SB), Y13
	VMOVDQU blkShuf5A<>(SB), Y15
	VMOVDQU blkShuf5B<>(SB), Y12
	VMOVDQU blkShuf5C<>(SB), Y11
	VMOVDQU blkShuf5D<>(SB), Y10

row5:
	MOVQ DI, R11
	MOVQ SI, R12
	MOVQ R10, CX

col5:
	VMOVDQU      0(R12), X0
	VINSERTI128  $1, 20(R12), Y0, Y0
	VMOVDQU      4(R12), X1
	VINSERTI128  $1, 24(R12), Y1, Y1

	VPSHUFB    Y15, Y0, Y2
	VPSHUFB    Y12, Y1, Y3
	VPOR       Y3, Y2, Y2
	VPMADDUBSW Y14, Y2, Y2
	VPMADDWD   Y13, Y2, Y2

	VPSHUFB Y11, Y0, Y4
	VPSHUFB Y10, Y1, Y5
	VPOR    Y5, Y4, Y4
	VPADDD  Y4, Y2, Y2

	VPADDD  (R11), Y2, Y2
	VMOVDQU Y2, (R11)

	ADDQ $40, R12
	ADDQ $32, R11
	SUBQ $8, CX
	JNZ  col5

	ADDQ R8, SI
	DECQ R9
	JNZ  row5

	VZEROUPPER
	RET

// func accumLumaStep8AVX2(sumY *uint32, yBase *byte, yStride, yRows, vecW int)
TEXT ·accumLumaStep8AVX2(SB), NOSPLIT, $0-40
	MOVQ sumY+0(FP), DI
	MOVQ yBase+8(FP), SI
	MOVQ yStride+16(FP), R8
	MOVQ yRows+24(FP), R9
	MOVQ vecW+32(FP), R10

	VPXOR   Y15, Y15, Y15
	VMOVDQU blkPack8<>(SB), Y14

row8:
	MOVQ DI, R11
	MOVQ SI, R12
	MOVQ R10, CX

col8:
	VMOVDQU (R12), Y0
	VPSADBW Y15, Y0, Y0
	VPERMD  Y0, Y14, Y0
	VPADDD  (R11), X0, X0
	VMOVDQU X0, (R11)
	ADDQ    $32, R12
	ADDQ    $16, R11
	SUBQ    $4, CX
	JNZ     col8

	ADDQ R8, SI
	DECQ R9
	JNZ  row8

	VZEROUPPER
	RET

// func accumChromaStep4AVX2(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)
TEXT ·accumChromaStep4AVX2(SB), NOSPLIT, $0-48
	MOVQ  sumCb+0(FP), DI
	MOVQ  sumCr+8(FP), SI
	MOVQ  cbLine+16(FP), R8
	MOVQ  crLine+24(FP), R9
	MOVL  yWeight+32(FP), AX
	MOVQ  vecW+40(FP), CX

	// Each chroma sample carries horizontal weight 2, so total weight = 2 * yWeight.
	ADDL        AX, AX
	VMOVD       AX, X14
	VPBROADCASTW X14, Y14

loopC4:
	VPMOVZXBW (R8), Y0
	VPMADDWD  Y14, Y0, Y0
	VPADDD    (DI), Y0, Y0
	VMOVDQU   Y0, (DI)

	VPMOVZXBW (R9), Y1
	VPMADDWD  Y14, Y1, Y1
	VPADDD    (SI), Y1, Y1
	VMOVDQU   Y1, (SI)

	ADDQ $16, R8
	ADDQ $16, R9
	ADDQ $32, DI
	ADDQ $32, SI
	SUBQ $8, CX
	JNZ  loopC4

	VZEROUPPER
	RET

// func accumChromaStep5AVX2(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)
TEXT ·accumChromaStep5AVX2(SB), NOSPLIT, $0-48
	MOVQ sumCb+0(FP), DI
	MOVQ sumCr+8(FP), SI
	MOVQ cbLine+16(FP), R8
	MOVQ crLine+24(FP), R9
	MOVL yWeight+32(FP), AX
	MOVQ vecW+40(FP), CX

	VMOVDQU      blkChroma5Shuf<>(SB), Y15
	VMOVDQU      blkChroma5Wgt<>(SB), Y14
	VMOVDQU      blkOnesW<>(SB), Y13
	VMOVD        AX, X12
	VPBROADCASTD X12, Y12

loopC5:
	VMOVDQU     0(R8), X0
	VINSERTI128 $1, 4(R8), Y0, Y0
	VPSHUFB     Y15, Y0, Y0
	VPMADDUBSW  Y14, Y0, Y0
	VPMADDWD    Y13, Y0, Y0
	VPMULLD     Y12, Y0, Y0
	VPADDD      (DI), Y0, Y0
	VMOVDQU     Y0, (DI)

	VMOVDQU     0(R9), X1
	VINSERTI128 $1, 4(R9), Y1, Y1
	VPSHUFB     Y15, Y1, Y1
	VPMADDUBSW  Y14, Y1, Y1
	VPMADDWD    Y13, Y1, Y1
	VPMULLD     Y12, Y1, Y1
	VPADDD      (SI), Y1, Y1
	VMOVDQU     Y1, (SI)

	ADDQ $20, R8
	ADDQ $20, R9
	ADDQ $32, DI
	ADDQ $32, SI
	SUBQ $8, CX
	JNZ  loopC5

	VZEROUPPER
	RET

// func accumChromaStep8AVX2(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)
TEXT ·accumChromaStep8AVX2(SB), NOSPLIT, $0-48
	MOVQ sumCb+0(FP), DI
	MOVQ sumCr+8(FP), SI
	MOVQ cbLine+16(FP), R8
	MOVQ crLine+24(FP), R9
	MOVL yWeight+32(FP), AX
	MOVQ vecW+40(FP), CX

	ADDL         AX, AX
	VMOVD        AX, X13
	VPBROADCASTW X13, Y13
	VMOVDQU      blkOnesB<>(SB), Y14

loopC8:
	VMOVDQU    (R8), Y0
	VPMADDUBSW Y14, Y0, Y0
	VPMADDWD   Y13, Y0, Y0
	VPADDD     (DI), Y0, Y0
	VMOVDQU    Y0, (DI)

	VMOVDQU    (R9), Y1
	VPMADDUBSW Y14, Y1, Y1
	VPMADDWD   Y13, Y1, Y1
	VPADDD     (SI), Y1, Y1
	VMOVDQU    Y1, (SI)

	ADDQ $32, R8
	ADDQ $32, R9
	ADDQ $32, DI
	ADDQ $32, SI
	SUBQ $8, CX
	JNZ  loopC8

	VZEROUPPER
	RET

// func finishRow420AVX2(dst *color.RGBA, sampleRow *byte, sumY, sumCb, sumCr *uint32, inv uint32, vecW int)
//
// Computes 8 sub-cell RGBA pixels per iteration using exact uint64 reciprocal
// multiplication (s * inv) >> 32 (valid for 2 <= n <= 4096) and exact
// color.YCbCrToRGB arithmetic.
TEXT ·finishRow420AVX2(SB), NOSPLIT, $0-56
	MOVQ dst+0(FP), DI
	MOVQ sampleRow+8(FP), SI
	MOVQ sumY+16(FP), R8
	MOVQ sumCb+24(FP), R9
	MOVQ sumCr+32(FP), R10
	MOVL inv+40(FP), AX
	MOVQ vecW+48(FP), CX

	// Broadcast 64-bit [uint32(inv), 0] across 4 qwords for VPMULUDQ.
	MOVL         AX, AX
	VMOVQ        AX, X15
	VPBROADCASTQ X15, Y15

	VPBROADCASTD blk128<>(SB), Y14
	VPBROADCASTD blk255<>(SB), Y13
	VPBROADCASTD blk0x10101<>(SB), Y12
	VPBROADCASTD blk91881<>(SB), Y11
	VPBROADCASTD blkNeg22554<>(SB), Y10
	VPBROADCASTD blkNeg46802<>(SB), Y9
	VPBROADCASTD blk116130<>(SB), Y8
	VPBROADCASTD blkAlpha<>(SB), Y7
	VPXOR        Y6, Y6, Y6

loopFin:
	// yv = (uint64(sumY) * inv) >> 32 -> 8x int32 in Y0
	VMOVDQU  (R8), Y0
	VPMULUDQ Y15, Y0, Y1
	VPSRLQ   $32, Y1, Y1
	VPSRLQ   $32, Y0, Y2
	VPMULUDQ Y15, Y2, Y2
	VPBLENDD $0xaa, Y2, Y1, Y0

	// cbv - 128 -> 8x int32 in Y1
	VMOVDQU  (R9), Y3
	VPMULUDQ Y15, Y3, Y1
	VPSRLQ   $32, Y1, Y1
	VPSRLQ   $32, Y3, Y2
	VPMULUDQ Y15, Y2, Y2
	VPBLENDD $0xaa, Y2, Y1, Y1
	VPSUBD   Y14, Y1, Y1

	// crv - 128 -> 8x int32 in Y2
	VMOVDQU  (R10), Y3
	VPMULUDQ Y15, Y3, Y4
	VPSRLQ   $32, Y4, Y4
	VPSRLQ   $32, Y3, Y5
	VPMULUDQ Y15, Y5, Y5
	VPBLENDD $0xaa, Y5, Y4, Y2
	VPSUBD   Y14, Y2, Y2

	// yy1 = yv * 0x10101 in Y0
	VPMULLD Y12, Y0, Y0

	// Red = clamp((yy1 + 91881*cr1) >> 16, 0, 255) -> Y3
	VPMULLD Y11, Y2, Y3
	VPADDD  Y0, Y3, Y3
	VPSRAD  $16, Y3, Y3
	VPMAXSD Y6, Y3, Y3
	VPMINSD Y13, Y3, Y3

	// Green = clamp((yy1 - 22554*cb1 - 46802*cr1) >> 16, 0, 255) -> Y4
	VPMULLD Y10, Y1, Y4
	VPMULLD Y9, Y2, Y5
	VPADDD  Y5, Y4, Y4
	VPADDD  Y0, Y4, Y4
	VPSRAD  $16, Y4, Y4
	VPMAXSD Y6, Y4, Y4
	VPMINSD Y13, Y4, Y4
	VPSLLD  $8, Y4, Y4
	VPOR    Y4, Y3, Y3

	// Blue = clamp((yy1 + 116130*cb1) >> 16, 0, 255) -> Y4
	VPMULLD Y8, Y1, Y4
	VPADDD  Y0, Y4, Y4
	VPSRAD  $16, Y4, Y4
	VPMAXSD Y6, Y4, Y4
	VPMINSD Y13, Y4, Y4
	VPSLLD  $16, Y4, Y4
	VPOR    Y4, Y3, Y3
	VPOR    Y7, Y3, Y3

	VMOVDQU Y3, (DI)
	TESTQ   SI, SI
	JZ      noSample
	VMOVDQU Y3, (SI)
	ADDQ    $32, SI

noSample:
	ADDQ $32, DI
	ADDQ $32, R8
	ADDQ $32, R9
	ADDQ $32, R10
	SUBQ $8, CX
	JNZ  loopFin

	VZEROUPPER
	RET
