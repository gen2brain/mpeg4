//go:build !noasm

package mpeg4

const mcVector = false

//go:noescape
func idctIslowSSE2(b *[64]int32)

//go:noescape
func idctXvidSSE2(b *[64]int32)

//go:noescape
func qpelFilterSSE2(dst *uint8, dstride int, src *uint8, stride, step, w, h, frac, rnd int)

func qpelFilterVector(dst []uint8, dstride int, src []uint8, stride, step, w, h, frac, rnd int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w-1+7*step]
	qpelFilterSSE2(&dst[0], dstride, &src[0], stride, step, w, h, frac, rnd)
}

func dspInit() {
	dspSets = append(dspSets, dspSet{"sse2", func() {
		islowKernel, xvidKernel = idctIslowSSE2, idctXvidSSE2
		qpelKernel = qpelFilterVector
	}})
}
