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
