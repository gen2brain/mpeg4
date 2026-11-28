//go:build riscv64 && riscv64.rva23u64 && go1.26 && !noasm

#include "textflag.h"

// func putBlockRVV(dst *uint8, stride int, b *[64]int32)
TEXT ·putBlockRVV(SB), NOSPLIT, $0-24
	MOV dst+0(FP), X10
	MOV stride+8(FP), X11
	MOV b+16(FP), X12
	MOV $8, X13
	MOV $255, X5
put:
	VSETIVLI $8, E32, M2, TA, MA, X0
	VLE32V (X12), V2
	VMAXVX X0, V2, V2
	VMINVX X5, V2, V2
	VSETIVLI $8, E16, M1, TA, MA, X0
	VNSRLWI $0, V2, V4
	VSETIVLI $8, E8, MF2, TA, MA, X0
	VNSRLWI $0, V4, V5
	VSE8V V5, (X10)
	ADD $32, X12
	ADD X11, X10
	ADDI $-1, X13
	BNEZ X13, put
	RET

// func addBlockRVV(dst *uint8, stride int, b *[64]int32)
TEXT ·addBlockRVV(SB), NOSPLIT, $0-24
	MOV dst+0(FP), X10
	MOV stride+8(FP), X11
	MOV b+16(FP), X12
	MOV $8, X13
	MOV $255, X5
add:
	VSETIVLI $8, E8, MF2, TA, MA, X0
	VLE8V (X10), V8
	VSETIVLI $8, E32, M2, TA, MA, X0
	VLE32V (X12), V2
	VZEXTVF4 V8, V6
	VADDVV V6, V2, V2
	VMAXVX X0, V2, V2
	VMINVX X5, V2, V2
	VSETIVLI $8, E16, M1, TA, MA, X0
	VNSRLWI $0, V2, V4
	VSETIVLI $8, E8, MF2, TA, MA, X0
	VNSRLWI $0, V4, V5
	VSE8V V5, (X10)
	ADD $32, X12
	ADD X11, X10
	ADDI $-1, X13
	BNEZ X13, add
	RET
