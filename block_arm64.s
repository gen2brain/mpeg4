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
