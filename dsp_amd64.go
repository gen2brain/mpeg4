//go:build !noasm

package mpeg4

const mcVector = false

//go:noescape
func idctIslowSSE2(b *[64]int32)

//go:noescape
func idctXvidSSE2(b *[64]int32)

func dspInit() {
	dspSets = append(dspSets, dspSet{"sse2", func() { islowKernel, xvidKernel = idctIslowSSE2, idctXvidSSE2 }})
}
