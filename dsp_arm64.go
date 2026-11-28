//go:build !noasm

package mpeg4

const (
	mcVector  = false
	avgVector = true
)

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

//go:noescape
func putBlockNEON(dst *uint8, stride int, b *[64]int32)

//go:noescape
func addBlockNEON(dst *uint8, stride int, b *[64]int32)

func putBlockVector(dst []uint8, stride int, b *[64]int32) {
	_ = dst[7*stride+7]
	putBlockNEON(&dst[0], stride, b)
}

func addBlockVector(dst []uint8, stride int, b *[64]int32) {
	_ = dst[7*stride+7]
	addBlockNEON(&dst[0], stride, b)
}

//go:noescape
func averageNEON(dst *uint8, dstride int, src *uint8, stride, w, h int)

func averageVector(dst []uint8, dstride int, src []uint8, stride, w, h int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w-1]
	averageNEON(&dst[0], dstride, &src[0], stride, w, h)
}

func dspInit() {
	dspSets = append(dspSets, dspSet{"neon", func() {
		islowKernel, xvidKernel = idctIslowNEON, idctXvidNEON
		qpelKernel = qpelFilterVector
		putBlockKernel, addBlockKernel = putBlockVector, addBlockVector
		averageKernel = averageVector
	}})
}
