//go:build !noasm

package mpeg4

const mcVector = false

//go:noescape
func idctIslowNEON(b *[64]int32)

//go:noescape
func idctXvidNEON(b *[64]int32)

func dspInit() {
	dspSets = append(dspSets, dspSet{"neon", func() { islowKernel, xvidKernel = idctIslowNEON, idctXvidNEON }})
}
