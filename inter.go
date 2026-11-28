package mpeg4

import "encoding/binary"

type mv struct{ x, y int32 }

var lutMVD = newLUT(13, mvdCodes[:])

type mvCell struct {
	v   mv
	gen uint32
}

type mvGrid struct {
	w, h  int
	gen   uint32
	cells []mvCell
}

func (g *mvGrid) init(mbw, mbh int) {
	g.w, g.h = 2*mbw, 2*mbh
	if cap(g.cells) < g.w*g.h {
		g.cells = make([]mvCell, g.w*g.h)
	}
	g.cells = g.cells[:g.w*g.h]
	g.reset()
}

func (g *mvGrid) reset() {
	if g.gen++; g.gen == 0 {
		clear(g.cells)
		g.gen = 1
	}
}

func (g *mvGrid) at(r, c int) (mv, bool) {
	if r < 0 || c < 0 || r >= g.h || c >= g.w {
		return mv{}, false
	}
	if cell := g.cells[r*g.w+c]; cell.gen == g.gen {
		return cell.v, true
	}

	return mv{}, false
}

func (g *mvGrid) set(mbx, mby, blk int, v mv) {
	r, c := 2*mby+blk>>1, 2*mbx+blk&1
	g.cells[r*g.w+c] = mvCell{v, g.gen}
}

func (g *mvGrid) setMB(mbx, mby int, v mv) {
	for blk := range 4 {
		g.set(mbx, mby, blk, v)
	}
}

func median3(a, b, c int32) int32 { return max(min(a, b), min(max(a, b), c)) }

var mvCandidates = [4][3][2]int{
	{{0, -1}, {-1, 0}, {-1, 2}},
	{{0, 0}, {-1, 1}, {-1, 2}},
	{{1, -1}, {0, 0}, {0, 1}},
	{{1, 0}, {0, 0}, {0, 1}},
}

func (g *mvGrid) predict(mbx, mby, blk int) mv {
	var cand [3]mv
	var ok [3]bool
	n := 0
	for i, d := range mvCandidates[blk] {
		cand[i], ok[i] = g.at(2*mby+d[0], 2*mbx+d[1])
		if ok[i] {
			n++
		}
	}
	switch n {
	case 0:
		return mv{}
	case 1:
		for i := range ok {
			if ok[i] {
				return cand[i]
			}
		}
	}

	return mv{median3(cand[0].x, cand[1].x, cand[2].x), median3(cand[0].y, cand[1].y, cand[2].y)}
}

func readMVComponent(br *bitReader, fcode int, pred int32) (int32, error) {
	v, ok := lutMVD.read(br)
	if !ok {
		return 0, ErrInvalid
	}
	data := int32(v - 32)
	f := int32(1) << (fcode - 1)
	delta := data
	if f > 1 && data != 0 {
		res := int32(br.read(fcode - 1))
		mag := (abs32(data)-1)*f + res + 1
		if data < 0 {
			mag = -mag
		}
		delta = mag
	}
	r := pred + delta
	low, high := -32*f, 32*f-1
	if r < low {
		r += 64 * f
	}
	if r > high {
		r -= 64 * f
	}

	return r, nil
}

func readMV(br *bitReader, fcode int, pred mv) (mv, error) {
	x, err := readMVComponent(br, fcode, pred.x)
	if err != nil {
		return mv{}, err
	}
	y, err := readMVComponent(br, fcode, pred.y)

	return mv{x, y}, err
}

var chromaRound = [4][]int32{
	{0, 1, 1, 1},
	{0, 0, 1, 1, 1, 1, 1, 2},
	{0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 2, 2},
	{0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 2},
}

func chromaComponent(sum int32, k int) int32 {
	d := int32(4 * k)
	q, r := sum/d, sum%d
	if r < 0 {
		q, r = q-1, r+d
	}

	return 2*q + chromaRound[k-1][r]
}

func chromaMV(mvs []mv) mv {
	var sx, sy int32
	for _, m := range mvs {
		sx += m.x
		sy += m.y
	}

	return mv{chromaComponent(sx, len(mvs)), chromaComponent(sy, len(mvs))}
}

type plane struct {
	pix           []uint8
	stride        int
	width, height int
	clipW, clipH  int
	frame         []uint8
	parity        int
}

func (p *plane) fetch(x, y int) int32 {
	x = max(0, min(p.width-1, x))
	if p.frame != nil {
		return int32(p.frame[max(0, min(2*p.height-1, 2*y+p.parity))*(p.stride/2)+x])
	}
	y = max(0, min(p.height-1, y))

	return int32(p.pix[y*p.stride+x])
}

type mcScratch struct {
	edge  [17 * 17]uint8
	ext   [17 * 24]uint8
	stage [23 * 16]uint8
}

func mcHalf(sc *mcScratch, dst []uint8, dstride int, ref *plane, x0, y0 int, m mv, w, h, rnd int, clip bool) {
	ix, iy := x0+int(m.x>>1), y0+int(m.y>>1)
	hx, hy := m.x&1 != 0, m.y&1 != 0
	if clip {
		ix, iy = min(ref.clipW, ix), min(ref.clipH, iy)
		hx, hy = hx && ix != ref.clipW, hy && iy != ref.clipH
	}
	var src []uint8
	stride := ref.stride
	if ix >= 0 && iy >= 0 && ix+w+1 <= ref.width && iy+h+1 <= ref.height {
		src = ref.pix[iy*stride+ix:]
	} else {
		ref.block(sc.edge[:], 17, ix, iy, w+1, h+1)
		src, stride = sc.edge[:], 17
	}
	if mcVector {
		mode := 0
		if hx {
			mode |= 1
		}
		if hy {
			mode |= 2
		}
		putHalfKernel(dst, dstride, src, stride, w, h, mode, rnd)
		return
	}
	switch {
	case hx && hy:
		putHV(dst, dstride, src, stride, w, h, rnd)
	case hx:
		putH(dst, dstride, src, stride, w, h, rnd)
	case hy:
		putV(dst, dstride, src, stride, w, h, rnd)
	default:
		putCopy(dst, dstride, src, stride, w, h)
	}
}

func putHalfGo(dst []uint8, dstride int, src []uint8, stride, w, h, mode, rnd int) {
	switch mode {
	case 3:
		putHV(dst, dstride, src, stride, w, h, rnd)
	case 1:
		putH(dst, dstride, src, stride, w, h, rnd)
	case 2:
		putV(dst, dstride, src, stride, w, h, rnd)
	default:
		putCopy(dst, dstride, src, stride, w, h)
	}
}

func putCopy(dst []uint8, dstride int, src []uint8, stride, w, h int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w-1]
	for j := range h {
		d, s := dst[j*dstride:], src[j*stride:]
		binary.LittleEndian.PutUint64(d, binary.LittleEndian.Uint64(s))
		if w == 16 {
			binary.LittleEndian.PutUint64(d[8:], binary.LittleEndian.Uint64(s[8:]))
		}
	}
}

func (p *plane) block(dst []uint8, dstride, x, y, w, h int) {
	for j := range h {
		row := dst[j*dstride : j*dstride+w]
		if p.frame != nil {
			for i := range row {
				row[i] = uint8(p.fetch(x+i, y+j))
			}
			continue
		}
		yy := max(0, min(p.height-1, y+j))
		src := p.pix[yy*p.stride : yy*p.stride+p.width]
		lo, hi := min(max(0, -x), w), max(0, min(w, p.width-x))
		for i := 0; i < lo; i++ {
			row[i] = src[0]
		}
		if hi > lo {
			copy(row[lo:hi], src[x+lo:x+hi])
		}
		for i := max(hi, lo); i < w; i++ {
			row[i] = src[p.width-1]
		}
	}
}

const (
	lowBits = 0x0303030303030303
	keep7   = 0x7f7f7f7f7f7f7f7f
	keep6   = 0x3f3f3f3f3f3f3f3f
	ones    = 0x0101010101010101
)

func avg8(a, b uint64, rnd int) uint64 {
	if rnd == 0 {
		return a | b - (a^b)>>1&keep7
	}

	return a&b + (a^b)>>1&keep7
}

func avg4x8(a, b, c, d uint64, rnd int) uint64 {
	lo := a&lowBits + b&lowBits + c&lowBits + d&lowBits + uint64(2-rnd)*ones
	return a>>2&keep6 + b>>2&keep6 + c>>2&keep6 + d>>2&keep6 + lo>>2&lowBits
}

func putH(dst []uint8, dstride int, src []uint8, stride, w, h, rnd int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w]
	for j := range h {
		d, s := dst[j*dstride:], src[j*stride:]
		for i := 0; i < w; i += 8 {
			binary.LittleEndian.PutUint64(d[i:], avg8(binary.LittleEndian.Uint64(s[i:]), binary.LittleEndian.Uint64(s[i+1:]), rnd))
		}
	}
}

func putV(dst []uint8, dstride int, src []uint8, stride, w, h, rnd int) {
	_, _ = dst[(h-1)*dstride+w-1], src[h*stride+w-1]
	for j := range h {
		d, s, t := dst[j*dstride:], src[j*stride:], src[(j+1)*stride:]
		for i := 0; i < w; i += 8 {
			binary.LittleEndian.PutUint64(d[i:], avg8(binary.LittleEndian.Uint64(s[i:]), binary.LittleEndian.Uint64(t[i:]), rnd))
		}
	}
}

func putHV(dst []uint8, dstride int, src []uint8, stride, w, h, rnd int) {
	_, _ = dst[(h-1)*dstride+w-1], src[h*stride+w]
	le := binary.LittleEndian
	for j := range h {
		d, s, t := dst[j*dstride:], src[j*stride:], src[(j+1)*stride:]
		for i := 0; i < w; i += 8 {
			le.PutUint64(d[i:], avg4x8(le.Uint64(s[i:]), le.Uint64(s[i+1:]), le.Uint64(t[i:]), le.Uint64(t[i+1:]), rnd))
		}
	}
}

func readCoefs(br *bitReader, mode int, pos int, inv *[64]uint8, qf *[64]int32) error {
	for {
		last, run, level, err := readCoefEvent(br, mode, 1)
		if err != nil {
			return err
		}
		if pos += run; pos >= 64 {
			return ErrInvalid
		}
		qf[inv[pos]] = max(-2048, min(2047, int32(level)))
		pos++
		if last {
			return nil
		}
	}
}

func decodeInterBlock(br *bitReader, qp int32, altScan bool, mode int, quantMPEG bool, matrix *[64]uint8, out *[64]int32) (bool, error) {
	*out = [64]int32{}
	inv := &inverseScans[scanZZ]
	if altScan {
		inv = &inverseScans[scanV]
	}
	even := 1 - qp&1
	var sum int32
	dc := true
	for pos := 0; ; pos++ {
		last, run, level, err := readCoefEvent(br, mode, 1)
		if err != nil {
			return false, err
		}
		if pos += run; pos >= 64 {
			return false, ErrInvalid
		}
		i := inv[pos]
		q := max(-2048, min(2047, int32(level)))
		var f int32
		if quantMPEG {
			s := int32(1)
			if q < 0 {
				s = -1
			}
			f = (2*q + s) * int32(matrix[i]) * qp / 16
		} else {
			f = (2*abs32(q)+1)*qp - even
			if q < 0 {
				f = -f
			}
		}
		f = max(-2048, min(2047, f))
		out[i] = f
		dc = dc && i == 0
		sum += f
		if last {
			break
		}
	}
	if quantMPEG && sum&1 == 0 {
		out[63] ^= 1
		dc = false
	}

	return dc, nil
}

func decodeShortIntraBlock(br *bitReader, coded bool, qp int32, out *[64]int32) (bool, error) {
	var qf [64]int32
	dc := int32(br.read(8))
	switch dc {
	case 0, 128:
		return false, ErrInvalid
	case 255:
		dc = 128
	}
	if coded {
		if err := readCoefs(br, coefShort, 1, &inverseScans[scanZZ], &qf); err != nil {
			return false, err
		}
	}
	dequantH263(&qf, out, qp, true)
	out[0] = 8 * dc

	return !coded, nil
}

func qpelFilterGo(dst []uint8, dstride int, src []uint8, stride, step, w, h, frac, rnd int) {
	_, _ = dst[(h-1)*dstride+w-1], src[(h-1)*stride+w-1+7*step]
	for j := range h {
		d, s := dst[j*dstride:j*dstride+w], src[j*stride:]
		for i := range d {
			t := func(k int) int { return int(s[i+k*step]) }
			acc := 20*(t(3)+t(4)) - 6*(t(2)+t(5)) + 3*(t(1)+t(6)) - (t(0) + t(7))
			v := max(0, min(255, (acc+16-rnd)>>5))
			switch frac {
			case 1:
				v = (v + t(3) + 1 - rnd) >> 1
			case 3:
				v = (v + t(4) + 1 - rnd) >> 1
			}
			d[i] = uint8(v)
		}
	}
}

func mcQpel(sc *mcScratch, dst []uint8, dstride int, ref *plane, x0, y0 int, m mv, w, h, rnd int, clip bool) {
	ix, iy := x0+int(m.x>>2), y0+int(m.y>>2)
	fx, fy := int(m.x&3), int(m.y&3)
	if clip {
		if ix >= ref.clipW {
			ix, fx = ref.clipW, 0
		}
		if iy >= ref.clipH {
			iy, fy = ref.clipH, 0
		}
	}
	w1, h1 := w+1, h+1
	if fx == 0 && fy == 0 {
		if ix >= 0 && iy >= 0 && ix+w <= ref.width && iy+h <= ref.height {
			if mcVector {
				putHalfKernel(dst, dstride, ref.pix[iy*ref.stride+ix:], ref.stride, w, h, 0, 0)
			} else {
				putCopy(dst, dstride, ref.pix[iy*ref.stride+ix:], ref.stride, w, h)
			}
		} else {
			ref.block(dst, dstride, ix, iy, w, h)
		}
		return
	}
	const es = 24
	ext := sc.ext[:]
	if ix >= 0 && iy >= 0 && ix+w1 <= ref.width && iy+h1 <= ref.height {
		for j := range h1 {
			copy(ext[j*es+3:j*es+3+w1], ref.pix[(iy+j)*ref.stride+ix:])
		}
	} else {
		ref.block(ext[3:], es, ix, iy, w1, h1)
	}
	for j := range h1 {
		row := ext[j*es : j*es+w1+6]
		for k := range 3 {
			row[2-k] = row[3+k]
			row[3+w1+k] = row[3+w1-1-k]
		}
	}
	if fy == 0 {
		qpelKernel(dst, dstride, ext, es, 1, w, h, fx, rnd)
		return
	}
	stage := sc.stage[:]
	if fx == 0 {
		for j := range h1 {
			copy(stage[(j+3)*16:(j+3)*16+w], ext[j*es+3:])
		}
	} else {
		qpelKernel(stage[3*16:], 16, ext, es, 1, w, h1, fx, rnd)
	}
	for k := range 3 {
		copy(stage[(2-k)*16:(2-k)*16+w], stage[(3+k)*16:])
		copy(stage[(3+h1+k)*16:(3+h1+k)*16+w], stage[(3+h1-1-k)*16:])
	}
	qpelKernel(dst, dstride, stage, 16, 16, w, h, fy, rnd)
}
