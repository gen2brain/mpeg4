package mpeg4

var (
	islowKernel    = islowGo
	xvidKernel     = xvidGo
	putHalfKernel  = putHalfGo
	averageKernel  = averageGo
	qpelKernel     = qpelFilterGo
	putBlockKernel = putBlockGo
	addBlockKernel = addBlockGo
)

type dspSet struct {
	name string
	set  func()
}

var dspSets []dspSet

func init() {
	dspInit()
	if len(dspSets) > 0 {
		dspSets[len(dspSets)-1].set()
	}
}

func dspGo() {
	islowKernel = islowGo
	xvidKernel = xvidGo
	putHalfKernel = putHalfGo
	averageKernel = averageGo
	qpelKernel = qpelFilterGo
	putBlockKernel = putBlockGo
	addBlockKernel = addBlockGo
}
