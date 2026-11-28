//go:build riscv64 && riscv64.rva23u64 && go1.26 && !noasm

#include "textflag.h"

// func putHalfRVV(dst *uint8, dstride int, src *uint8, stride, w, h, mode, rnd int)
TEXT ·putHalfRVV(SB), NOSPLIT, $0-64
	MOV dst+0(FP), X10
	MOV dstride+8(FP), X11
	MOV src+16(FP), X12
	MOV stride+24(FP), X13
	MOV w+32(FP), X14
	MOV h+40(FP), X15
	MOV mode+48(FP), X16
	MOV rnd+56(FP), X17
	VSETVLI X14, E8, M1, TA, MA, X0
	BEQZ X16, copy
	MOV $3, X5
	BEQ X5, X16, hv
	SLLI $1, X17, X6
	WORD $0x00a31073
	MOV $1, X5
	BEQ X5, X16, hor

	VLE8V (X12), V1
ver:
	ADD X13, X12
	VLE8V (X12), V2
	VAADDUVV V2, V1, V3
	VSE8V V3, (X10)
	VMVVV V2, V1
	ADD X11, X10
	ADDI $-1, X15
	BNEZ X15, ver
	RET

hor:
	ADD $1, X12, X6
	VLE8V (X12), V1
	VLE8V (X6), V2
	VAADDUVV V2, V1, V3
	VSE8V V3, (X10)
	ADD X13, X12
	ADD X11, X10
	ADDI $-1, X15
	BNEZ X15, hor
	RET

copy:
	VLE8V (X12), V1
	VSE8V V1, (X10)
	ADD X13, X12
	ADD X11, X10
	ADDI $-1, X15
	BNEZ X15, copy
	RET

hv:
	MOV $2, X7
	SUB X17, X7
	ADD $1, X12, X6
	VLE8V (X12), V1
	VLE8V (X6), V2
	VWADDUVV V2, V1, V4
hvloop:
	ADD X13, X12
	ADD $1, X12, X6
	VLE8V (X12), V1
	VLE8V (X6), V2
	VWADDUWV V1, V4, V6
	VWADDUWV V2, V6, V6
	VWADDUWX X7, V6, V6
	VNSRLWI $2, V6, V3
	VSE8V V3, (X10)
	VWADDUVV V2, V1, V4
	ADD X11, X10
	ADDI $-1, X15
	BNEZ X15, hvloop
	RET

// func averageRVV(dst *uint8, dstride int, src *uint8, stride, w, h int)
TEXT ·averageRVV(SB), NOSPLIT, $0-48
	MOV dst+0(FP), X10
	MOV dstride+8(FP), X11
	MOV src+16(FP), X12
	MOV stride+24(FP), X13
	MOV w+32(FP), X14
	MOV h+40(FP), X15
	VSETVLI X14, E8, M1, TA, MA, X0
	WORD $0x00a05073
avg:
	VLE8V (X10), V1
	VLE8V (X12), V2
	VAADDUVV V2, V1, V3
	VSE8V V3, (X10)
	ADD X13, X12
	ADD X11, X10
	ADDI $-1, X15
	BNEZ X15, avg
	RET
