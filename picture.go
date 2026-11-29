package mpeg4

import (
	"encoding/binary"
	"time"
)

// Picture is a decoded picture in 8-bit 4:2:0.
type Picture struct {
	// Width and Height are the displayed size.
	Width, Height int

	Y, Cb, Cr        []uint8
	StrideY, StrideC int

	// SARWidth and SARHeight are the pixel aspect ratio, 0 when unknown.
	SARWidth, SARHeight int

	pts time.Duration
}

type mbInfo struct {
	skipped bool
	four    bool
	field   bool
	mvs     [4]mv
	fmv     [2]mv
	fsel    [2]bool
}

type frame struct {
	mbw, mbh         int
	width, height    int
	parW, parH       int
	time             int64
	res              int
	y, cb, cr        []uint8
	strideY, strideC int
	info             []mbInfo
	pic              Picture
	scratch          mcScratch
}

func newFrame(mbw, mbh int) *frame {
	f := &frame{mbw: mbw, mbh: mbh, strideY: mbw * 16, strideC: mbw * 8}
	f.y = make([]uint8, f.strideY*mbh*16)
	f.cb = make([]uint8, f.strideC*mbh*8)
	f.cr = make([]uint8, f.strideC*mbh*8)
	f.info = make([]mbInfo, mbw*mbh)

	return f
}

func (f *frame) picture() *Picture {
	f.pic = Picture{Width: f.width, Height: f.height, Y: f.y, Cb: f.cb, Cr: f.cr, StrideY: f.strideY, StrideC: f.strideC, SARWidth: f.parW, SARHeight: f.parH}
	if f.res > 0 {
		r := int64(f.res)
		f.pic.pts = time.Duration(f.time/r)*time.Second + time.Duration(f.time%r)*time.Second/time.Duration(r)
	}

	return &f.pic
}

func clampPixel(v int32) uint8 {
	return uint8(max(0, min(255, v)))
}

func (f *frame) putIntraBlock(i, mbx, mby int, fieldDCT bool, b *[64]int32) {
	var dst []uint8
	var off, stride int
	switch {
	case i < 4:
		dst, stride = f.y, f.strideY
		x, y := mbx*16+(i&1)*8, mby*16
		if fieldDCT {
			off, stride = (y+i>>1)*f.strideY+x, 2*f.strideY
		} else {
			off = (y+(i>>1)*8)*f.strideY + x
		}
	case i == 4:
		dst, stride, off = f.cb, f.strideC, mby*8*f.strideC+mbx*8
	default:
		dst, stride, off = f.cr, f.strideC, mby*8*f.strideC+mbx*8
	}
	putBlockKernel(dst[off:], stride, b)
}

func putBlockGo(dst []uint8, stride int, b *[64]int32) {
	for r := range 8 {
		row := dst[r*stride : r*stride+8]
		for c := range row {
			row[c] = clampPixel(b[r*8+c])
		}
	}
}

type mbDst struct {
	y      []uint8
	ys     int
	cb, cr []uint8
	cs     int
}

func (f *frame) dst(mbx, mby int) mbDst {
	return mbDst{f.y[mby*16*f.strideY+mbx*16:], f.strideY, f.cb[mby*8*f.strideC+mbx*8:], f.cr[mby*8*f.strideC+mbx*8:], f.strideC}
}

func tmpDst(y *[256]uint8, c *[2][64]uint8) mbDst { return mbDst{y[:], 16, c[0][:], c[1][:], 8} }

func (d mbDst) average(y *[256]uint8, c *[2][64]uint8) {
	if avgVector {
		averageKernel(d.y, d.ys, y[:], 16, 16, 16)
		averageKernel(d.cb, d.cs, c[0][:], 8, 8, 8)
		averageKernel(d.cr, d.cs, c[1][:], 8, 8, 8)
		return
	}
	averageGo(d.y, d.ys, y[:], 16, 16, 16)
	averageGo(d.cb, d.cs, c[0][:], 8, 8, 8)
	averageGo(d.cr, d.cs, c[1][:], 8, 8, 8)
}

func (f *frame) predictMB(refs *[3]plane, mbx, mby int, mvs []mv, rnd int, qpel bool, d mbDst) {
	mc := mcHalf
	if qpel {
		mc = mcQpel
	}
	if len(mvs) == 1 {
		mc(&f.scratch, d.y, d.ys, &refs[0], mbx*16, mby*16, mvs[0], 16, 16, rnd, false)
	} else {
		for i, m := range mvs {
			mc(&f.scratch, d.y[(i>>1)*8*d.ys+(i&1)*8:], d.ys, &refs[0], mbx*16+(i&1)*8, mby*16+(i>>1)*8, m, 8, 8, rnd, true)
		}
	}
	var cm mv
	if qpel {
		var half [4]mv
		for i, m := range mvs {
			half[i] = mv{m.x / 2, m.y / 2}
		}
		cm = chromaMV(half[:len(mvs)])
	} else {
		cm = chromaMV(mvs)
	}
	clip := len(mvs) == 4
	mcHalf(&f.scratch, d.cb, d.cs, &refs[1], mbx*8, mby*8, cm, 8, 8, rnd, clip)
	mcHalf(&f.scratch, d.cr, d.cs, &refs[2], mbx*8, mby*8, cm, 8, 8, rnd, clip)
}

func (f *frame) addBlock(i, mbx, mby int, fieldDCT bool, b *[64]int32) {
	var dst []uint8
	var off, stride int
	switch {
	case i < 4 && fieldDCT:
		dst, stride = f.y, 2*f.strideY
		off = (mby*16+i>>1)*f.strideY + mbx*16 + (i&1)*8
	case i < 4:
		dst, stride = f.y, f.strideY
		off = (mby*16+(i>>1)*8)*f.strideY + mbx*16 + (i&1)*8
	case i == 4:
		dst, stride, off = f.cb, f.strideC, mby*8*f.strideC+mbx*8
	default:
		dst, stride, off = f.cr, f.strideC, mby*8*f.strideC+mbx*8
	}
	addBlockKernel(dst[off:], stride, b)
}

func addBlockGo(dst []uint8, stride int, b *[64]int32) {
	for r := range 8 {
		row := dst[r*stride : r*stride+8]
		for c := range row {
			row[c] = clampPixel(int32(row[c]) + b[r*8+c])
		}
	}
}

func averageGo(dst []uint8, dstride int, src []uint8, stride, w, h int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w-1]
	for j := range h {
		d, s := dst[j*dstride:], src[j*stride:]
		for i := 0; i < w; i += 8 {
			binary.LittleEndian.PutUint64(d[i:], avg8(binary.LittleEndian.Uint64(d[i:]), binary.LittleEndian.Uint64(s[i:]), 0))
		}
	}
}

func (p *plane) field(parity bool) plane {
	o := 0
	if parity {
		o = 1
	}

	return plane{p.pix[o*p.stride:], 2 * p.stride, p.width, p.height / 2, p.clipW, p.clipH / 2, p.pix, o}
}

func div2Round(v int32) int32 { return v>>1 | v&1 }

func (f *frame) predictField(refs *[3]plane, mbx, mby int, fmv [2]mv, fsel [2]bool, rnd int, qpel bool, d mbDst) {
	for k := range 2 {
		m := fmv[k]
		luma := refs[0].field(fsel[k])
		if qpel {
			mcQpel(&f.scratch, d.y[k*d.ys:], 2*d.ys, &luma, mbx*16, mby*8, m, 8, 8, rnd, false)
			mcQpel(&f.scratch, d.y[k*d.ys+8:], 2*d.ys, &luma, mbx*16+8, mby*8, m, 8, 8, rnd, false)
		} else {
			mcHalf(&f.scratch, d.y[k*d.ys:], 2*d.ys, &luma, mbx*16, mby*8, m, 16, 8, rnd, false)
		}
		cm := mv{div2Round(m.x), div2Round(m.y)}
		if qpel {
			cm = mv{div2Round(m.x / 2), div2Round(m.y >> 1)}
		}
		cb, cr := refs[1].field(fsel[k]), refs[2].field(fsel[k])
		mcHalf(&f.scratch, d.cb[k*d.cs:], 2*d.cs, &cb, mbx*8, mby*4, cm, 8, 4, rnd, false)
		mcHalf(&f.scratch, d.cr[k*d.cs:], 2*d.cs, &cr, mbx*8, mby*4, cm, 8, 4, rnd, false)
	}
}
