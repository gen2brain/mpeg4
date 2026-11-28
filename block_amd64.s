//go:build !noasm

#include "textflag.h"

// func putBlockSSE2(dst *uint8, stride int, b *[64]int32)
TEXT ·putBlockSSE2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ stride+8(FP), DX
	MOVQ b+16(FP), SI
	MOVQ $8, CX

put:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	PACKSSLW X1, X0
	PACKUSWB X0, X0
	MOVQ X0, (DI)
	ADDQ $32, SI
	ADDQ DX, DI
	DECQ CX
	JNZ put
	RET

// func addBlockSSE2(dst *uint8, stride int, b *[64]int32)
TEXT ·addBlockSSE2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ stride+8(FP), DX
	MOVQ b+16(FP), SI
	MOVQ $8, CX
	PXOR X2, X2

add:
	MOVOU 0(SI), X0
	MOVOU 16(SI), X1
	PACKSSLW X1, X0
	MOVQ (DI), X1
	PUNPCKLBW X2, X1
	PADDSW X1, X0
	PACKUSWB X0, X0
	MOVQ X0, (DI)
	ADDQ $32, SI
	ADDQ DX, DI
	DECQ CX
	JNZ add
	RET

// func averageSSE2(dst *uint8, dstride int, src *uint8, stride, w, h int)
TEXT ·averageSSE2(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ dstride+8(FP), DX
	MOVQ src+16(FP), SI
	MOVQ stride+24(FP), BX
	MOVQ w+32(FP), AX
	MOVQ h+40(FP), CX
	CMPQ AX, $16
	JNE avg8

avg16:
	MOVOU (DI), X0
	MOVOU (SI), X1
	PAVGB X1, X0
	MOVOU X0, (DI)
	ADDQ DX, DI
	ADDQ BX, SI
	DECQ CX
	JNZ avg16
	RET

avg8:
	MOVQ (DI), X0
	MOVQ (SI), X1
	PAVGB X1, X0
	MOVQ X0, (DI)
	ADDQ DX, DI
	ADDQ BX, SI
	DECQ CX
	JNZ avg8
	RET
