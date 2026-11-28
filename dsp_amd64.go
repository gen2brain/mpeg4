//go:build !noasm

package mpeg4

//go:noescape
func idctIslowSSE2(b *[64]int32)

func dspInit() {
	dspSets = append(dspSets, dspSet{"sse2", func() { islowKernel = idctIslowSSE2 }})
}
