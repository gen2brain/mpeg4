package mpeg4

// Picture is a decoded picture in 8-bit 4:2:0.
type Picture struct {
	// Width and Height are the displayed size.
	Width, Height int

	Y, Cb, Cr        []uint8
	StrideY, StrideC int
}

type frame struct {
	mbw, mbh         int
	y, cb, cr        []uint8
	strideY, strideC int
}

func newFrame(mbw, mbh int) *frame {
	f := &frame{mbw: mbw, mbh: mbh, strideY: mbw * 16, strideC: mbw * 8}
	f.y = make([]uint8, f.strideY*mbh*16)
	f.cb = make([]uint8, f.strideC*mbh*8)
	f.cr = make([]uint8, f.strideC*mbh*8)

	return f
}

func (f *frame) picture(w, h int) *Picture {
	return &Picture{Width: w, Height: h, Y: f.y, Cb: f.cb, Cr: f.cr, StrideY: f.strideY, StrideC: f.strideC}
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
	for r := range 8 {
		row := dst[off+r*stride : off+r*stride+8]
		for c := range row {
			row[c] = clampPixel(b[r*8+c])
		}
	}
}
