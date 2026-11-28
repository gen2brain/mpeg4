//go:build riscv64 && riscv64.rva23u64 && go1.26 && !noasm

package mpeg4

//go:noescape
func idctIslowRVV(b *[64]int32)

//go:noescape
func idctXvidRVV(b *[64]int32)

func dspInit() {
	dspSets = append(dspSets, dspSet{"rvv", func() { islowKernel, xvidKernel = idctIslowRVV, idctXvidRVV }})
}
