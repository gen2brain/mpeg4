//go:build !noasm

package mpeg4

const (
	mcVector  = false
	avgVector = true
)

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

//go:noescape
func putBlockSSE2(dst *uint8, stride int, b *[64]int32)

//go:noescape
func addBlockSSE2(dst *uint8, stride int, b *[64]int32)

func putBlockVector(dst []uint8, stride int, b *[64]int32) {
	_ = dst[7*stride+7]
	putBlockSSE2(&dst[0], stride, b)
}

func addBlockVector(dst []uint8, stride int, b *[64]int32) {
	_ = dst[7*stride+7]
	addBlockSSE2(&dst[0], stride, b)
}

//go:noescape
func averageSSE2(dst *uint8, dstride int, src *uint8, stride, w, h int)

func averageVector(dst []uint8, dstride int, src []uint8, stride, w, h int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w-1]
	averageSSE2(&dst[0], dstride, &src[0], stride, w, h)
}

func dspInit() {
	dspSets = append(dspSets, dspSet{"sse2", func() {
		islowKernel, xvidKernel = idctIslowSSE2, idctXvidSSE2
		qpelKernel = qpelFilterVector
		putBlockKernel, addBlockKernel = putBlockVector, addBlockVector
		averageKernel = averageVector
	}})
}
