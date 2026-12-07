//go:build arm64

#include "textflag.h"

// ARMv8-A baseline NEON encodings absent from Go's arm64 assembler mnemonics:
//   MUL    Vd.4S, Vn.4S, Vm.4S   (integer vector multiply, 4x32-bit)
//   SSHR   Vd.4S, Vn.4S, #16     (signed arithmetic right shift by 16, 4x32-bit)
//   SMAX   Vd.4S, Vn.4S, Vm.4S   (signed vector maximum, 4x32-bit)
//   SMIN   Vd.4S, Vn.4S, Vm.4S   (signed vector minimum, 4x32-bit)
//   UMULL  Vd.2D, Vn.2S, Vm.2S   (unsigned widening multiply low 2x32->2x64)
//   UMULL2 Vd.2D, Vn.4S, Vm.4S   (unsigned widening multiply high 2x32->2x64)
//   UZP2   Vd.4S, Vn.4S, Vm.4S   (unzip odd 32-bit elements = high halves of 64-bit products)
//   UADDLP Vd.8H, Vn.16B         (unsigned pairwise add and lengthen 16x8->8x16)
//   UADDLP Vd.4S, Vn.8H          (unsigned pairwise add and lengthen 8x16->4x32)
//   UADDLP Vd.2D, Vn.4S          (unsigned pairwise add and lengthen 4x32->2x64)
//   UZP1   Vd.4S, Vn.4S, Vm.4S   (unzip even 32-bit elements)
#define VMUL_4S(Vm, Vn, Vd)    WORD $(0x4EA09C00 | ((Vm)<<16) | ((Vn)<<5) | (Vd))
#define VSSHR_4S_16(Vn, Vd)    WORD $(0x4F300400 | ((Vn)<<5) | (Vd))
#define VSMAX_4S(Vm, Vn, Vd)   WORD $(0x4EA06400 | ((Vm)<<16) | ((Vn)<<5) | (Vd))
#define VSMIN_4S(Vm, Vn, Vd)   WORD $(0x4EA06C00 | ((Vm)<<16) | ((Vn)<<5) | (Vd))
#define VUMULL_2D(Vm, Vn, Vd)  WORD $(0x2EA0C000 | ((Vm)<<16) | ((Vn)<<5) | (Vd))
#define VUMULL2_2D(Vm, Vn, Vd) WORD $(0x6EA0C000 | ((Vm)<<16) | ((Vn)<<5) | (Vd))
#define VUZP1_4S(Vm, Vn, Vd)   WORD $(0x4E801800 | ((Vm)<<16) | ((Vn)<<5) | (Vd))
#define VUZP2_4S(Vm, Vn, Vd)   WORD $(0x4E805800 | ((Vm)<<16) | ((Vn)<<5) | (Vd))
#define VUADDLP_8H(Vn, Vd)     WORD $(0x6E202800 | ((Vn)<<5) | (Vd))
#define VUADDLP_4S(Vn, Vd)     WORD $(0x6E602800 | ((Vn)<<5) | (Vd))
#define VUADDLP_2D(Vn, Vd)     WORD $(0x6EA02800 | ((Vn)<<5) | (Vd))

// Step-5 luma table-lookup indices (0xff produces 0 under VTBL).
DATA blkNEON5A<>+0(SB)/8, $0x0807060503020100
DATA blkNEON5A<>+8(SB)/8, $0xffffffff0d0c0b0a
GLOBL blkNEON5A<>(SB), RODATA|NOPTR, $16

DATA blkNEON5B<>+0(SB)/8, $0xffffffffffffffff
DATA blkNEON5B<>+8(SB)/8, $0x0e0d0c0bffffffff
GLOBL blkNEON5B<>(SB), RODATA|NOPTR, $16

DATA blkNEON5C<>+0(SB)/8, $0xffffff09ffffff04
DATA blkNEON5C<>+8(SB)/8, $0xffffffffffffff0e
GLOBL blkNEON5C<>(SB), RODATA|NOPTR, $16

DATA blkNEON5D<>+0(SB)/8, $0xffffffffffffffff
DATA blkNEON5D<>+8(SB)/8, $0xffffff0fffffffff
GLOBL blkNEON5D<>(SB), RODATA|NOPTR, $16

// func accumLumaStep4NEON(sumY *uint32, yBase *byte, yStride, yRows, vecW int)
TEXT ·accumLumaStep4NEON(SB), NOSPLIT, $0-40
	MOVD sumY+0(FP), R0
	MOVD yBase+8(FP), R1
	MOVD yStride+16(FP), R2
	MOVD yRows+24(FP), R3
	MOVD vecW+32(FP), R4

row4:
	MOVD R0, R5
	MOVD R1, R6
	MOVD R4, R7

col4:
	VLD1.P 16(R6), [V0.B16]
	VUADDLP_8H(0, 0)
	VUADDLP_4S(0, 0)
	VLD1   (R5), [V1.S4]
	VADD   V0.S4, V1.S4, V1.S4
	VST1.P [V1.S4], 16(R5)
	SUBS   $4, R7
	BNE    col4

	ADD  R2, R1
	SUBS $1, R3
	BNE  row4
	RET

// func accumLumaStep5NEON(sumY *uint32, yBase *byte, yStride, yRows, vecW int)
TEXT ·accumLumaStep5NEON(SB), NOSPLIT, $0-40
	MOVD sumY+0(FP), R0
	MOVD yBase+8(FP), R1
	MOVD yStride+16(FP), R2
	MOVD yRows+24(FP), R3
	MOVD vecW+32(FP), R4

	MOVD $blkNEON5A<>(SB), R8
	VLD1 (R8), [V16.B16]
	MOVD $blkNEON5B<>(SB), R8
	VLD1 (R8), [V17.B16]
	MOVD $blkNEON5C<>(SB), R8
	VLD1 (R8), [V18.B16]
	MOVD $blkNEON5D<>(SB), R8
	VLD1 (R8), [V19.B16]

row5:
	MOVD R0, R5
	MOVD R1, R6
	MOVD R4, R7

col5:
	ADD  $4, R6, R8
	VLD1 (R6), [V0.B16]
	VLD1 (R8), [V1.B16]

	VTBL V16.B16, [V0.B16], V2.B16
	VTBL V17.B16, [V1.B16], V3.B16
	VORR V3.B16, V2.B16, V2.B16
	VUADDLP_8H(2, 2)
	VUADDLP_4S(2, 2)

	VTBL V18.B16, [V0.B16], V4.B16
	VTBL V19.B16, [V1.B16], V5.B16
	VORR V5.B16, V4.B16, V4.B16
	VADD V4.S4, V2.S4, V2.S4

	VLD1   (R5), [V6.S4]
	VADD   V2.S4, V6.S4, V6.S4
	VST1.P [V6.S4], 16(R5)

	ADD  $20, R6
	SUBS $4, R7
	BNE  col5

	ADD  R2, R1
	SUBS $1, R3
	BNE  row5
	RET

// func accumLumaStep8NEON(sumY *uint32, yBase *byte, yStride, yRows, vecW int)
TEXT ·accumLumaStep8NEON(SB), NOSPLIT, $0-40
	MOVD sumY+0(FP), R0
	MOVD yBase+8(FP), R1
	MOVD yStride+16(FP), R2
	MOVD yRows+24(FP), R3
	MOVD vecW+32(FP), R4

row8:
	MOVD R0, R5
	MOVD R1, R6
	MOVD R4, R7

col8:
	VLD1.P 16(R6), [V0.B16]
	VLD1.P 16(R6), [V1.B16]
	VUADDLP_8H(0, 0)
	VUADDLP_4S(0, 0)
	VUADDLP_2D(0, 0)
	VUADDLP_8H(1, 1)
	VUADDLP_4S(1, 1)
	VUADDLP_2D(1, 1)
	VUZP1_4S(1, 0, 0)
	VLD1   (R5), [V2.S4]
	VADD   V0.S4, V2.S4, V2.S4
	VST1.P [V2.S4], 16(R5)
	SUBS   $4, R7
	BNE    col8

	ADD  R2, R1
	SUBS $1, R3
	BNE  row8
	RET

// func accumChromaStep4NEON(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)
TEXT ·accumChromaStep4NEON(SB), NOSPLIT, $0-48
	MOVD  sumCb+0(FP), R0
	MOVD  sumCr+8(FP), R1
	MOVD  cbLine+16(FP), R2
	MOVD  crLine+24(FP), R3
	MOVWU yWeight+32(FP), R4
	MOVD  vecW+40(FP), R5

	ADD  R4, R4, R4
	VDUP R4, V16.S4

loopC4:
	MOVD.P 8(R2), R6
	VMOV   R6, V0.D[0]
	VUXTL  V0.B8, V0.H8
	VUADDLP_4S(0, 0)
	VMUL_4S(16, 0, 0)
	VLD1   (R0), [V2.S4]
	VADD   V0.S4, V2.S4, V2.S4
	VST1.P [V2.S4], 16(R0)

	MOVD.P 8(R3), R6
	VMOV   R6, V1.D[0]
	VUXTL  V1.B8, V1.H8
	VUADDLP_4S(1, 1)
	VMUL_4S(16, 1, 1)
	VLD1   (R1), [V3.S4]
	VADD   V1.S4, V3.S4, V3.S4
	VST1.P [V3.S4], 16(R1)

	SUBS $4, R5
	BNE  loopC4
	RET

// func accumChromaStep5NEON(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)
//
// Processes 4 outputs per iteration (consuming 10 consecutive chroma bytes):
//   out[0] = (2*c[0] + 2*c[1] + 1*c[2]) * yWeight
//   out[1] = (1*c[2] + 2*c[3] + 2*c[4]) * yWeight
//   out[2] = (2*c[5] + 2*c[6] + 1*c[7]) * yWeight
//   out[3] = (1*c[7] + 2*c[8] + 2*c[9]) * yWeight
TEXT ·accumChromaStep5NEON(SB), NOSPLIT, $0-48
	MOVD  sumCb+0(FP), R0
	MOVD  sumCr+8(FP), R1
	MOVD  cbLine+16(FP), R2
	MOVD  crLine+24(FP), R3
	MOVWU yWeight+32(FP), R4
	MOVD  vecW+40(FP), R5

loopC5:
	// Cb pair 0..1 (c[0..4])
	MOVBU 0(R2), R6
	MOVBU 1(R2), R7
	MOVBU 2(R2), R8
	MOVBU 3(R2), R9
	MOVBU 4(R2), R10
	ADD   R7, R6, R11
	ADD   R11<<1, R8, R11
	MUL   R4, R11, R11
	MOVWU 0(R0), R12
	ADD   R11, R12, R12
	MOVW  R12, 0(R0)

	ADD   R10, R9, R11
	ADD   R11<<1, R8, R11
	MUL   R4, R11, R11
	MOVWU 4(R0), R12
	ADD   R11, R12, R12
	MOVW  R12, 4(R0)

	// Cb pair 2..3 (c[5..9])
	MOVBU 5(R2), R6
	MOVBU 6(R2), R7
	MOVBU 7(R2), R8
	MOVBU 8(R2), R9
	MOVBU 9(R2), R10
	ADD   R7, R6, R11
	ADD   R11<<1, R8, R11
	MUL   R4, R11, R11
	MOVWU 8(R0), R12
	ADD   R11, R12, R12
	MOVW  R12, 8(R0)

	ADD   R10, R9, R11
	ADD   R11<<1, R8, R11
	MUL   R4, R11, R11
	MOVWU 12(R0), R12
	ADD   R11, R12, R12
	MOVW  R12, 12(R0)

	// Cr pair 0..1 (c[0..4])
	MOVBU 0(R3), R6
	MOVBU 1(R3), R7
	MOVBU 2(R3), R8
	MOVBU 3(R3), R9
	MOVBU 4(R3), R10
	ADD   R7, R6, R11
	ADD   R11<<1, R8, R11
	MUL   R4, R11, R11
	MOVWU 0(R1), R12
	ADD   R11, R12, R12
	MOVW  R12, 0(R1)

	ADD   R10, R9, R11
	ADD   R11<<1, R8, R11
	MUL   R4, R11, R11
	MOVWU 4(R1), R12
	ADD   R11, R12, R12
	MOVW  R12, 4(R1)

	// Cr pair 2..3 (c[5..9])
	MOVBU 5(R3), R6
	MOVBU 6(R3), R7
	MOVBU 7(R3), R8
	MOVBU 8(R3), R9
	MOVBU 9(R3), R10
	ADD   R7, R6, R11
	ADD   R11<<1, R8, R11
	MUL   R4, R11, R11
	MOVWU 8(R1), R12
	ADD   R11, R12, R12
	MOVW  R12, 8(R1)

	ADD   R10, R9, R11
	ADD   R11<<1, R8, R11
	MUL   R4, R11, R11
	MOVWU 12(R1), R12
	ADD   R11, R12, R12
	MOVW  R12, 12(R1)

	ADD  $10, R2
	ADD  $10, R3
	ADD  $16, R0
	ADD  $16, R1
	SUBS $4, R5
	BNE  loopC5
	RET

// func accumChromaStep8NEON(sumCb, sumCr *uint32, cbLine, crLine *byte, yWeight uint32, vecW int)
TEXT ·accumChromaStep8NEON(SB), NOSPLIT, $0-48
	MOVD  sumCb+0(FP), R0
	MOVD  sumCr+8(FP), R1
	MOVD  cbLine+16(FP), R2
	MOVD  crLine+24(FP), R3
	MOVWU yWeight+32(FP), R4
	MOVD  vecW+40(FP), R5

	ADD  R4, R4, R4
	VDUP R4, V16.S4

loopC8:
	VLD1.P 16(R2), [V0.B16]
	VUADDLP_8H(0, 0)
	VUADDLP_4S(0, 0)
	VMUL_4S(16, 0, 0)
	VLD1   (R0), [V2.S4]
	VADD   V0.S4, V2.S4, V2.S4
	VST1.P [V2.S4], 16(R0)

	VLD1.P 16(R3), [V1.B16]
	VUADDLP_8H(1, 1)
	VUADDLP_4S(1, 1)
	VMUL_4S(16, 1, 1)
	VLD1   (R1), [V3.S4]
	VADD   V1.S4, V3.S4, V3.S4
	VST1.P [V3.S4], 16(R1)

	SUBS $4, R5
	BNE  loopC8
	RET

// func finishRow420NEON(dst *color.RGBA, sampleRow *byte, sumY, sumCb, sumCr *uint32, inv uint32, vecW int)
TEXT ·finishRow420NEON(SB), NOSPLIT, $0-56
	MOVD  dst+0(FP), R0
	MOVD  sampleRow+8(FP), R1
	MOVD  sumY+16(FP), R2
	MOVD  sumCb+24(FP), R3
	MOVD  sumCr+32(FP), R4
	MOVWU inv+40(FP), R5
	MOVD  vecW+48(FP), R6

	VDUP R5, V16.S4
	MOVD $128, R9
	VDUP R9, V17.S4
	MOVD $255, R9
	VDUP R9, V18.S4
	MOVD $0x10101, R9
	VDUP R9, V19.S4
	MOVD $91881, R9
	VDUP R9, V20.S4
	MOVD $-22554, R9
	VDUP R9, V21.S4
	MOVD $-46802, R9
	VDUP R9, V22.S4
	MOVD $116130, R9
	VDUP R9, V23.S4
	MOVD $0xff000000, R9
	VDUP R9, V24.S4
	VEOR V25.B16, V25.B16, V25.B16 // 0

loopFin:
	// yv = (uint64(sumY) * inv) >> 32 -> V0.S4
	VLD1.P 16(R2), [V0.S4]
	VUMULL_2D(16, 0, 1)
	VUMULL2_2D(16, 0, 2)
	VUZP2_4S(2, 1, 0)

	// cb1 = ((uint64(sumCb) * inv) >> 32) - 128 -> V1.S4
	VLD1.P 16(R3), [V3.S4]
	VUMULL_2D(16, 3, 4)
	VUMULL2_2D(16, 3, 5)
	VUZP2_4S(5, 4, 1)
	VSUB V17.S4, V1.S4, V1.S4

	// cr1 = ((uint64(sumCr) * inv) >> 32) - 128 -> V2.S4
	VLD1.P 16(R4), [V3.S4]
	VUMULL_2D(16, 3, 4)
	VUMULL2_2D(16, 3, 5)
	VUZP2_4S(5, 4, 2)
	VSUB V17.S4, V2.S4, V2.S4

	// yy1 = yv * 0x10101 -> V0.S4
	VMUL_4S(19, 0, 0)

	// Red = clamp((yy1 + 91881*cr1) >> 16, 0, 255) -> V3.S4
	VMUL_4S(20, 2, 3)
	VADD V0.S4, V3.S4, V3.S4
	VSSHR_4S_16(3, 3)
	VSMAX_4S(25, 3, 3)
	VSMIN_4S(18, 3, 3)

	// Green = clamp((yy1 - 22554*cb1 - 46802*cr1) >> 16, 0, 255) -> V4.S4
	VMUL_4S(21, 1, 4)
	VMUL_4S(22, 2, 5)
	VADD V5.S4, V4.S4, V4.S4
	VADD V0.S4, V4.S4, V4.S4
	VSSHR_4S_16(4, 4)
	VSMAX_4S(25, 4, 4)
	VSMIN_4S(18, 4, 4)
	VSHL $8, V4.S4, V4.S4
	VORR V4.B16, V3.B16, V3.B16

	// Blue = clamp((yy1 + 116130*cb1) >> 16, 0, 255) -> V4.S4
	VMUL_4S(23, 1, 4)
	VADD V0.S4, V4.S4, V4.S4
	VSSHR_4S_16(4, 4)
	VSMAX_4S(25, 4, 4)
	VSMIN_4S(18, 4, 4)
	VSHL $16, V4.S4, V4.S4
	VORR V4.B16, V3.B16, V3.B16
	VORR V24.B16, V3.B16, V3.B16

	VST1.P [V3.S4], 16(R0)
	CBZ    R1, noSample
	VST1.P [V3.S4], 16(R1)

noSample:
	SUBS $4, R6
	BNE  loopFin
	RET
