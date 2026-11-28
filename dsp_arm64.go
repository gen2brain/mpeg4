//go:build !noasm

package mpeg4

const mcVector = false

//go:noescape
func idctIslowNEON(b *[64]int32)

//go:noescape
func idctXvidNEON(b *[64]int32)

//go:noescape
func qpelFilterNEON(dst *uint8, dstride int, src *uint8, stride, step, w, h, frac, rnd int)

func qpelFilterVector(dst []uint8, dstride int, src []uint8, stride, step, w, h, frac, rnd int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w-1+7*step]
	qpelFilterNEON(&dst[0], dstride, &src[0], stride, step, w, h, frac, rnd)
}

func dspInit() {
	dspSets = append(dspSets, dspSet{"neon", func() {
		islowKernel, xvidKernel = idctIslowNEON, idctXvidNEON
		qpelKernel = qpelFilterVector
	}})
}
