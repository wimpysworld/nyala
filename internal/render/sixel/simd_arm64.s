//go:build arm64

#include "textflag.h"

// ARMv8-A baseline NEON encodings absent from Go's arm64 assembler mnemonics:
//   MUL  Vd.4S, Vn.4S, Vm.4S   (integer vector multiply, 4x32-bit)
//   SSHR Vd.4S, Vn.4S, #19     (signed arithmetic right shift by 19, 4x32-bit)
//   SMAX Vd.4S, Vn.4S, Vm.4S   (signed vector maximum, 4x32-bit)
//   SMIN Vd.4S, Vn.4S, Vm.4S   (signed vector minimum, 4x32-bit)
#define VMUL_4S(Vm, Vn, Vd)  WORD $(0x4EA09C00 | ((Vm)<<16) | ((Vn)<<5) | (Vd))
#define VSSHR_4S_19(Vn, Vd)  WORD $(0x4F2D0400 | ((Vn)<<5) | (Vd))
#define VSMAX_4S(Vm, Vn, Vd) WORD $(0x4EA06400 | ((Vm)<<16) | ((Vn)<<5) | (Vd))
#define VSMIN_4S(Vm, Vn, Vd) WORD $(0x4EA06C00 | ((Vm)<<16) | ((Vn)<<5) | (Vd))

// func mapYCbCr420PairRowNEON(dst0, dst1, y0, y1, cb, cr, lut *uint8, pairs int)
//
// Processes pairs chroma samples (must be a positive even integer) across two
// vertically adjacent 4:2:0 rows (pairs*2 pixels per row), matching scalar
// ycbcrLUTKey bit-for-bit using baseline ARMv8-A NEON.
TEXT ·mapYCbCr420PairRowNEON(SB), NOSPLIT, $0-64
	MOVD dst0+0(FP), R0
	MOVD dst1+8(FP), R1
	MOVD y0+16(FP), R2
	MOVD y1+24(FP), R3
	MOVD cb+32(FP), R4
	MOVD cr+40(FP), R5
	MOVD lut+48(FP), R6
	MOVD pairs+56(FP), R7

	MOVD $128, R9
	VDUP R9, V16.S4
	MOVD $91881, R9
	VDUP R9, V17.S4
	MOVD $-22554, R9
	VDUP R9, V18.S4
	MOVD $-46802, R9
	VDUP R9, V19.S4
	MOVD $116130, R9
	VDUP R9, V20.S4
	MOVD $0x10101, R9
	VDUP R9, V21.S4
	VEOR V22.B16, V22.B16, V22.B16 // 0
	MOVD $31, R9
	VDUP R9, V23.S4

loop:
	// Load 2 cb bytes -> [cb0, cb0, cb1, cb1] in V0.S4, then subtract 128.
	MOVBU.P 1(R4), R9
	MOVBU.P 1(R4), R10
	VMOV    R9, V0.S[0]
	VMOV    R9, V0.S[1]
	VMOV    R10, V0.S[2]
	VMOV    R10, V0.S[3]
	VSUB    V16.S4, V0.S4, V0.S4

	// Load 2 cr bytes -> [cr0, cr0, cr1, cr1] in V1.S4, then subtract 128.
	MOVBU.P 1(R5), R9
	MOVBU.P 1(R5), R10
	VMOV    R9, V1.S[0]
	VMOV    R9, V1.S[1]
	VMOV    R10, V1.S[2]
	VMOV    R10, V1.S[3]
	VSUB    V16.S4, V1.S4, V1.S4

	// Shared chroma terms: V2=rCr, V3=gCbCr, V4=bCb.
	VMUL_4S(17, 1, 2)
	VMUL_4S(18, 0, 3)
	VMUL_4S(19, 1, 4)
	VADD V4.S4, V3.S4, V3.S4
	VMUL_4S(20, 0, 4)

	// Row 0: load 4 luma bytes -> V5.S4 = y * 0x10101.
	MOVWU.P 4(R2), R9
	VMOV    R9, V5.S[0]
	VUXTL   V5.B8, V5.H8
	VUXTL   V5.H4, V5.S4
	VMUL_4S(21, 5, 5)

	// Red channel -> clamp [0, 31] -> << 10.
	VADD V2.S4, V5.S4, V0.S4
	VSSHR_4S_19(0, 0)
	VSMAX_4S(22, 0, 0)
	VSMIN_4S(23, 0, 0)
	VSHL $10, V0.S4, V0.S4

	// Green channel -> clamp [0, 31] -> << 5 -> OR into V0.
	VADD V3.S4, V5.S4, V1.S4
	VSSHR_4S_19(1, 1)
	VSMAX_4S(22, 1, 1)
	VSMIN_4S(23, 1, 1)
	VSHL $5, V1.S4, V1.S4
	VORR V1.B16, V0.B16, V0.B16

	// Blue channel -> clamp [0, 31] -> OR into V0.
	VADD V4.S4, V5.S4, V1.S4
	VSSHR_4S_19(1, 1)
	VSMAX_4S(22, 1, 1)
	VSMIN_4S(23, 1, 1)
	VORR V1.B16, V0.B16, V0.B16

	// Row 1: load 4 luma bytes -> V5.S4 = y * 0x10101.
	MOVWU.P 4(R3), R9
	VMOV    R9, V5.S[0]
	VUXTL   V5.B8, V5.H8
	VUXTL   V5.H4, V5.S4
	VMUL_4S(21, 5, 5)

	VADD V2.S4, V5.S4, V6.S4
	VSSHR_4S_19(6, 6)
	VSMAX_4S(22, 6, 6)
	VSMIN_4S(23, 6, 6)
	VSHL $10, V6.S4, V6.S4

	VADD V3.S4, V5.S4, V1.S4
	VSSHR_4S_19(1, 1)
	VSMAX_4S(22, 1, 1)
	VSMIN_4S(23, 1, 1)
	VSHL $5, V1.S4, V1.S4
	VORR V1.B16, V6.B16, V6.B16

	VADD V4.S4, V5.S4, V1.S4
	VSSHR_4S_19(1, 1)
	VSMAX_4S(22, 1, 1)
	VSMIN_4S(23, 1, 1)
	VORR V1.B16, V6.B16, V6.B16

	// Lookup 4 pixels for row 0.
	VMOV  V0.D[0], R9
	VMOV  V0.D[1], R10
	MOVWU R9, R11
	LSR   $32, R9, R12
	MOVBU (R6)(R11), R13
	MOVB  R13, 0(R0)
	MOVBU (R6)(R12), R14
	MOVB  R14, 1(R0)
	MOVWU R10, R11
	LSR   $32, R10, R12
	MOVBU (R6)(R11), R13
	MOVB  R13, 2(R0)
	MOVBU (R6)(R12), R14
	MOVB  R14, 3(R0)
	ADD   $4, R0

	// Lookup 4 pixels for row 1.
	VMOV  V6.D[0], R9
	VMOV  V6.D[1], R10
	MOVWU R9, R11
	LSR   $32, R9, R12
	MOVBU (R6)(R11), R13
	MOVB  R13, 0(R1)
	MOVBU (R6)(R12), R14
	MOVB  R14, 1(R1)
	MOVWU R10, R11
	LSR   $32, R10, R12
	MOVBU (R6)(R11), R13
	MOVB  R13, 2(R1)
	MOVBU (R6)(R12), R14
	MOVB  R14, 3(R1)
	ADD   $4, R1

	SUBS $2, R7
	BNE  loop
	RET

// func scanZeroRunNEON(p *byte, n int) int
//
// Returns the offset of the first non-zero byte in p[0:n], or n if all bytes
// are zero. Scans 16 bytes per iteration using ARM64 load-pair instructions.
TEXT ·scanZeroRunNEON(SB), NOSPLIT, $0-24
	MOVD p+0(FP), R0
	MOVD n+8(FP), R1
	MOVD R0, R2

loop16:
	CMP  $16, R1
	BLO  loop8
	LDP  0(R0), (R3, R4)
	ORR  R3, R4, R5
	CBNZ R5, found16
	ADD  $16, R0
	SUB  $16, R1
	B    loop16

loop8:
	CMP  $8, R1
	BLO  tail1
	MOVD (R0), R3
	CBNZ R3, found8
	ADD  $8, R0
	SUB  $8, R1
	B    loop8

tail1:
	CBZ   R1, done
	MOVBU (R0), R3
	CBNZ  R3, done
	ADD   $1, R0
	SUB   $1, R1
	B     tail1

found16:
	CBNZ R3, found8
	ADD  $8, R0
	MOVD R4, R3

found8:
	RBIT R3, R3
	CLZ  R3, R3
	LSR  $3, R3
	ADD  R3, R0

done:
	SUB  R2, R0
	MOVD R0, ret+16(FP)
	RET
