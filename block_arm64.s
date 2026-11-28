//go:build !noasm

#include "textflag.h"

// func putBlockNEON(dst *uint8, stride int, b *[64]int32)
TEXT ·putBlockNEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD b+16(FP), R2
	MOVD $8, R3
put:
	VLD1.P 32(R2), [V0.S4, V1.S4]
	WORD $0x0e614802
	WORD $0x4e614822
	WORD $0x2e212843
	FMOVD F3, (R0)
	ADD R1, R0, R0
	SUBS $1, R3, R3
	BNE put
	RET

// func addBlockNEON(dst *uint8, stride int, b *[64]int32)
TEXT ·addBlockNEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD b+16(FP), R2
	MOVD $8, R3
add:
	VLD1.P 32(R2), [V0.S4, V1.S4]
	WORD $0x0e614802
	WORD $0x4e614822
	FMOVD (R0), F4
	WORD $0x2f08a485
	WORD $0x4e650c42
	WORD $0x2e212843
	FMOVD F3, (R0)
	ADD R1, R0, R0
	SUBS $1, R3, R3
	BNE add
	RET

// func averageNEON(dst *uint8, dstride int, src *uint8, stride, w, h int)
TEXT ·averageNEON(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD dstride+8(FP), R1
	MOVD src+16(FP), R2
	MOVD stride+24(FP), R3
	MOVD w+32(FP), R4
	MOVD h+40(FP), R5
	CMP $16, R4
	BNE avg8
avg16:
	VLD1 (R0), [V0.B16]
	VLD1 (R2), [V1.B16]
	WORD $0x6e211400
	VST1 [V0.B16], (R0)
	ADD R1, R0, R0
	ADD R3, R2, R2
	SUBS $1, R5, R5
	BNE avg16
	RET
avg8:
	FMOVD (R0), F0
	FMOVD (R2), F1
	WORD $0x2e211400
	FMOVD F0, (R0)
	ADD R1, R0, R0
	ADD R3, R2, R2
	SUBS $1, R5, R5
	BNE avg8
	RET
