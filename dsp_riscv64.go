//go:build riscv64 && riscv64.rva23u64 && go1.26 && !noasm

package mpeg4

const (
	mcVector  = true
	avgVector = true
)

//go:noescape
func idctIslowRVV(b *[64]int32)

//go:noescape
func idctXvidRVV(b *[64]int32)

//go:noescape
func putHalfRVV(dst *uint8, dstride int, src *uint8, stride, w, h, mode, rnd int)

//go:noescape
func averageRVV(dst *uint8, dstride int, src *uint8, stride, w, h int)

//go:noescape
func qpelFilterRVV(dst *uint8, dstride int, src *uint8, stride, step, w, h, frac, rnd int)

func qpelFilterVector(dst []uint8, dstride int, src []uint8, stride, step, w, h, frac, rnd int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w-1+7*step]
	qpelFilterRVV(&dst[0], dstride, &src[0], stride, step, w, h, frac, rnd)
}

//go:noescape
func putBlockRVV(dst *uint8, stride int, b *[64]int32)

//go:noescape
func addBlockRVV(dst *uint8, stride int, b *[64]int32)

func putBlockVector(dst []uint8, stride int, b *[64]int32) {
	_ = dst[7*stride+7]
	putBlockRVV(&dst[0], stride, b)
}

func addBlockVector(dst []uint8, stride int, b *[64]int32) {
	_ = dst[7*stride+7]
	addBlockRVV(&dst[0], stride, b)
}

func putHalfVector(dst []uint8, dstride int, src []uint8, stride, w, h, mode, rnd int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1+mode>>1)*stride+w-1+mode&1]
	putHalfRVV(&dst[0], dstride, &src[0], stride, w, h, mode, rnd)
}

func averageVector(dst []uint8, dstride int, src []uint8, stride, w, h int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w-1]
	averageRVV(&dst[0], dstride, &src[0], stride, w, h)
}

func dspInit() {
	dspSets = append(dspSets, dspSet{"rvv", func() {
		islowKernel, xvidKernel = idctIslowRVV, idctXvidRVV
		putHalfKernel, averageKernel = putHalfVector, averageVector
		qpelKernel = qpelFilterVector
		putBlockKernel, addBlockKernel = putBlockVector, addBlockVector
	}})
}
