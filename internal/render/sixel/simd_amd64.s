//go:build amd64

#include "textflag.h"

DATA ycbcrDupIdx<>+0(SB)/4, $0
DATA ycbcrDupIdx<>+4(SB)/4, $0
DATA ycbcrDupIdx<>+8(SB)/4, $1
DATA ycbcrDupIdx<>+12(SB)/4, $1
DATA ycbcrDupIdx<>+16(SB)/4, $2
DATA ycbcrDupIdx<>+20(SB)/4, $2
DATA ycbcrDupIdx<>+24(SB)/4, $3
DATA ycbcrDupIdx<>+28(SB)/4, $3
GLOBL ycbcrDupIdx<>(SB), RODATA|NOPTR, $32

DATA ycbcr128<>+0(SB)/4, $128
GLOBL ycbcr128<>(SB), RODATA|NOPTR, $4

DATA ycbcr91881<>+0(SB)/4, $91881
GLOBL ycbcr91881<>(SB), RODATA|NOPTR, $4

DATA ycbcrNeg22554<>+0(SB)/4, $-22554
GLOBL ycbcrNeg22554<>(SB), RODATA|NOPTR, $4

DATA ycbcrNeg46802<>+0(SB)/4, $-46802
GLOBL ycbcrNeg46802<>(SB), RODATA|NOPTR, $4

DATA ycbcr116130<>+0(SB)/4, $116130
GLOBL ycbcr116130<>(SB), RODATA|NOPTR, $4

DATA ycbcr0x10101<>+0(SB)/4, $0x10101
GLOBL ycbcr0x10101<>(SB), RODATA|NOPTR, $4

DATA ycbcr31<>+0(SB)/4, $31
GLOBL ycbcr31<>(SB), RODATA|NOPTR, $4

// func mapYCbCr420PairRowAVX2(dst0, dst1, y0, y1, cb, cr, lut *uint8, pairs int)
//
// Processes pairs chroma samples (must be a positive multiple of 4) across two
// vertically adjacent 4:2:0 rows (pairs*2 pixels per row), matching scalar
// ycbcrLUTKey bit-for-bit.
TEXT ·mapYCbCr420PairRowAVX2(SB), NOSPLIT, $0-64
	MOVQ dst0+0(FP), DI
	MOVQ dst1+8(FP), SI
	MOVQ y0+16(FP), R8
	MOVQ y1+24(FP), R9
	MOVQ cb+32(FP), R10
	MOVQ cr+40(FP), R11
	MOVQ lut+48(FP), R12
	MOVQ pairs+56(FP), R13

	VMOVDQU      ycbcrDupIdx<>(SB), Y15
	VPBROADCASTD ycbcr128<>(SB), Y14
	VPBROADCASTD ycbcr91881<>(SB), Y13
	VPBROADCASTD ycbcrNeg22554<>(SB), Y12
	VPBROADCASTD ycbcrNeg46802<>(SB), Y11
	VPBROADCASTD ycbcr116130<>(SB), Y10
	VPBROADCASTD ycbcr0x10101<>(SB), Y9
	VPBROADCASTD ycbcr31<>(SB), Y8
	VPXOR        Y7, Y7, Y7

loop:
	// Load 4 chroma bytes, zero-extend to int32, duplicate each to 2 lanes:
	// [c0, c0, c1, c1, c2, c2, c3, c3] - 128.
	VPMOVZXBD (R10), X0
	VPERMD    Y0, Y15, Y0
	VPSUBD    Y14, Y0, Y0

	VPMOVZXBD (R11), X1
	VPERMD    Y1, Y15, Y1
	VPSUBD    Y14, Y1, Y1

	// Chroma offsets shared by row 0 and row 1.
	VPMULLD Y13, Y1, Y2       // rCr = 91881 * cr1
	VPMULLD Y12, Y0, Y3       // -22554 * cb1
	VPMULLD Y11, Y1, Y4       // -46802 * cr1
	VPADDD  Y4, Y3, Y3        // gCbCr = -22554*cb1 - 46802*cr1
	VPMULLD Y10, Y0, Y4       // bCb = 116130 * cb1

	// Row 0: 8 luma pixels -> 8 RGB555 keys in Y0.
	VPMOVZXBD (R8), Y5
	VPMULLD   Y9, Y5, Y5      // yy1 = y * 0x10101

	VPADDD  Y2, Y5, Y0
	VPSRAD  $19, Y0, Y0
	VPMAXSD Y7, Y0, Y0
	VPMINSD Y8, Y0, Y0
	VPSLLD  $10, Y0, Y0

	VPADDD  Y3, Y5, Y1
	VPSRAD  $19, Y1, Y1
	VPMAXSD Y7, Y1, Y1
	VPMINSD Y8, Y1, Y1
	VPSLLD  $5, Y1, Y1
	VPORD   Y1, Y0, Y0

	VPADDD  Y4, Y5, Y1
	VPSRAD  $19, Y1, Y1
	VPMAXSD Y7, Y1, Y1
	VPMINSD Y8, Y1, Y1
	VPORD   Y1, Y0, Y0

	// Row 1: 8 luma pixels -> 8 RGB555 keys in Y6.
	VPMOVZXBD (R9), Y5
	VPMULLD   Y9, Y5, Y5

	VPADDD  Y2, Y5, Y6
	VPSRAD  $19, Y6, Y6
	VPMAXSD Y7, Y6, Y6
	VPMINSD Y8, Y6, Y6
	VPSLLD  $10, Y6, Y6

	VPADDD  Y3, Y5, Y1
	VPSRAD  $19, Y1, Y1
	VPMAXSD Y7, Y1, Y1
	VPMINSD Y8, Y1, Y1
	VPSLLD  $5, Y1, Y1
	VPORD   Y1, Y6, Y6

	VPADDD  Y4, Y5, Y1
	VPSRAD  $19, Y1, Y1
	VPMAXSD Y7, Y1, Y1
	VPMINSD Y8, Y1, Y1
	VPORD   Y1, Y6, Y6

	// Lookup 8 pixels for row 0.
	VMOVQ         X0, AX
	MOVL          AX, BX
	SHRQ          $32, AX
	MOVB          (R12)(BX*1), CL
	MOVB          CL, 0(DI)
	MOVB          (R12)(AX*1), DL
	MOVB          DL, 1(DI)

	VPEXTRQ       $1, X0, AX
	MOVL          AX, BX
	SHRQ          $32, AX
	MOVB          (R12)(BX*1), CL
	MOVB          CL, 2(DI)
	MOVB          (R12)(AX*1), DL
	MOVB          DL, 3(DI)

	VEXTRACTI128  $1, Y0, X0
	VMOVQ         X0, AX
	MOVL          AX, BX
	SHRQ          $32, AX
	MOVB          (R12)(BX*1), CL
	MOVB          CL, 4(DI)
	MOVB          (R12)(AX*1), DL
	MOVB          DL, 5(DI)

	VPEXTRQ       $1, X0, AX
	MOVL          AX, BX
	SHRQ          $32, AX
	MOVB          (R12)(BX*1), CL
	MOVB          CL, 6(DI)
	MOVB          (R12)(AX*1), DL
	MOVB          DL, 7(DI)

	// Lookup 8 pixels for row 1.
	VMOVQ         X6, AX
	MOVL          AX, BX
	SHRQ          $32, AX
	MOVB          (R12)(BX*1), CL
	MOVB          CL, 0(SI)
	MOVB          (R12)(AX*1), DL
	MOVB          DL, 1(SI)

	VPEXTRQ       $1, X6, AX
	MOVL          AX, BX
	SHRQ          $32, AX
	MOVB          (R12)(BX*1), CL
	MOVB          CL, 2(SI)
	MOVB          (R12)(AX*1), DL
	MOVB          DL, 3(SI)

	VEXTRACTI128  $1, Y6, X6
	VMOVQ         X6, AX
	MOVL          AX, BX
	SHRQ          $32, AX
	MOVB          (R12)(BX*1), CL
	MOVB          CL, 4(SI)
	MOVB          (R12)(AX*1), DL
	MOVB          DL, 5(SI)

	VPEXTRQ       $1, X6, AX
	MOVL          AX, BX
	SHRQ          $32, AX
	MOVB          (R12)(BX*1), CL
	MOVB          CL, 6(SI)
	MOVB          (R12)(AX*1), DL
	MOVB          DL, 7(SI)

	ADDQ $4, R10
	ADDQ $4, R11
	ADDQ $8, R8
	ADDQ $8, R9
	ADDQ $8, DI
	ADDQ $8, SI
	SUBQ $4, R13
	JNZ  loop

	VZEROUPPER
	RET

// func scanZeroRunAVX2(p *byte, n int) int
//
// Returns the offset of the first non-zero byte in p[0:n], or n if all bytes
// are zero.
TEXT ·scanZeroRunAVX2(SB), NOSPLIT, $0-24
	MOVQ  p+0(FP), DI
	MOVQ  n+8(FP), SI
	MOVQ  DI, DX
	VPXOR Y0, Y0, Y0

loop64:
	CMPQ    SI, $64
	JB      loop32
	VMOVDQU (DI), Y1
	VPOR    32(DI), Y1, Y2
	VPTEST  Y2, Y2
	JNZ     found64
	ADDQ    $64, DI
	SUBQ    $64, SI
	JMP     loop64

loop32:
	CMPQ      SI, $32
	JB        loop8
	VPCMPEQB  (DI), Y0, Y1
	VPMOVMSKB Y1, AX
	XORL      $0xffffffff, AX
	JNZ       found32
	ADDQ      $32, DI
	SUBQ      $32, SI
	JMP       loop32

loop8:
	CMPQ  SI, $8
	JB    tail1
	MOVQ  (DI), AX
	TESTQ AX, AX
	JNZ   found8
	ADDQ  $8, DI
	SUBQ  $8, SI
	JMP   loop8

tail1:
	TESTQ SI, SI
	JZ    done
	CMPB  (DI), $0
	JNE   done
	INCQ  DI
	DECQ  SI
	JMP   tail1

found64:
	VPCMPEQB  Y1, Y0, Y1
	VPMOVMSKB Y1, AX
	XORL      $0xffffffff, AX
	JNZ       found32
	ADDQ      $32, DI
	VPCMPEQB  (DI), Y0, Y1
	VPMOVMSKB Y1, AX
	XORL      $0xffffffff, AX

found32:
	BSFL AX, AX
	ADDQ AX, DI
	JMP  done

found8:
	BSFQ AX, AX
	SHRQ $3, AX
	ADDQ AX, DI

done:
	SUBQ DI, DX
	NEGQ DX
	MOVQ DX, ret+16(FP)
	VZEROUPPER
	RET
