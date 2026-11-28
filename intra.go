package mpeg4

import "math/bits"

var (
	scanZigzag = [64]uint8{
		0, 1, 5, 6, 14, 15, 27, 28, 2, 4, 7, 13, 16, 26, 29, 42,
		3, 8, 12, 17, 25, 30, 41, 43, 9, 11, 18, 24, 31, 40, 44, 53,
		10, 19, 23, 32, 39, 45, 52, 54, 20, 22, 33, 38, 46, 51, 55, 60,
		21, 34, 37, 47, 50, 56, 59, 61, 35, 36, 48, 49, 57, 58, 62, 63,
	}
	scanAltH = [64]uint8{
		0, 1, 2, 3, 10, 11, 12, 13, 4, 5, 8, 9, 17, 16, 15, 14,
		6, 7, 19, 18, 26, 27, 28, 29, 20, 21, 24, 25, 30, 31, 32, 33,
		22, 23, 34, 35, 42, 43, 44, 45, 36, 37, 40, 41, 46, 47, 48, 49,
		38, 39, 50, 51, 56, 57, 58, 59, 52, 53, 54, 55, 60, 61, 62, 63,
	}
	scanAltV = [64]uint8{
		0, 4, 6, 20, 22, 36, 38, 52, 1, 5, 7, 21, 23, 37, 39, 53,
		2, 8, 19, 24, 34, 40, 50, 54, 3, 9, 18, 25, 35, 41, 51, 55,
		10, 17, 26, 30, 42, 46, 56, 60, 11, 16, 27, 31, 43, 47, 57, 61,
		12, 15, 28, 32, 44, 48, 58, 62, 13, 14, 29, 33, 45, 49, 59, 63,
	}
	defaultIntraMatrix = [64]uint8{
		8, 17, 18, 19, 21, 23, 25, 27, 17, 18, 19, 21, 23, 25, 27, 28,
		20, 21, 22, 23, 24, 26, 28, 30, 21, 22, 23, 24, 26, 28, 30, 32,
		22, 23, 24, 26, 28, 30, 32, 35, 23, 24, 26, 28, 30, 32, 35, 38,
		25, 26, 28, 30, 32, 35, 38, 41, 27, 28, 30, 32, 35, 38, 41, 45,
	}
	defaultInterMatrix = [64]uint8{
		16, 17, 18, 19, 20, 21, 22, 23, 17, 18, 19, 20, 21, 22, 23, 24,
		18, 19, 20, 21, 22, 23, 24, 25, 19, 20, 21, 22, 23, 24, 26, 27,
		20, 21, 22, 23, 25, 26, 27, 28, 21, 22, 23, 24, 26, 27, 28, 30,
		22, 23, 24, 26, 27, 28, 30, 31, 23, 24, 25, 27, 28, 30, 31, 33,
	}
	scanOrders   = [3]*[64]uint8{&scanZigzag, &scanAltH, &scanAltV}
	inverseScans = makeInverseScans()
)

const (
	scanZZ = iota
	scanH
	scanV
)

func makeInverseScans() (t [3][64]uint8) {
	for s, grid := range scanOrders {
		for raster, n := range grid {
			t[s][n] = uint8(raster)
		}
	}

	return t
}

func rasterMatrix(zigzag *[64]uint8) (m [64]uint8) {
	for raster, n := range scanZigzag {
		m[raster] = zigzag[n]
	}

	return m
}

func dcScaler(luma bool, qp int) int {
	switch {
	case qp <= 4:
		return 8
	case luma && qp <= 8:
		return 2 * qp
	case luma && qp <= 24:
		return qp + 8
	case luma:
		return 2*qp - 16
	case qp <= 24:
		return (qp + 13) / 2
	}

	return qp - 6
}

func useIntraDCVLC(thr, qp int) bool {
	switch thr {
	case 0:
		return true
	case 7:
		return false
	}

	return qp < 11+2*thr
}

func divRound(n, d int32) int32 {
	if n >= 0 {
		return (n + d/2) / d
	}

	return -((-n + d/2) / d)
}

type neighbor struct {
	gen uint32
	qp  int32
	dc  int32
	row [7]int32
	col [7]int32
}

type predGrid struct {
	w, h  int
	gen   uint32
	cells []neighbor
}

func (g *predGrid) init(w, h int) {
	g.w, g.h = w, h
	if cap(g.cells) < w*h {
		g.cells = make([]neighbor, w*h)
	}
	g.cells = g.cells[:w*h]
	g.reset()
}

func (g *predGrid) at(x, y int) *neighbor {
	if x < 0 || y < 0 || x >= g.w || y >= g.h {
		return nil
	}
	if n := &g.cells[y*g.w+x]; n.gen == g.gen {
		return n
	}

	return nil
}

func (g *predGrid) reset() {
	if g.gen++; g.gen == 0 {
		clear(g.cells)
		g.gen = 1
	}
}

type intraCtx struct {
	mode      int
	qp        int
	acPred    bool
	altScan   bool
	useDCVLC  bool
	quantMPEG bool
	matrix    *[64]uint8
	mismatch  bool
}

func blockPosition(mbx, mby, i int) (x, y int) {
	if i < 4 {
		return 2*mbx + i&1, 2*mby + i>>1
	}

	return mbx, mby
}

func readIntraDC(br *bitReader, luma bool) (int32, error) {
	l := &lutDCLuma
	if !luma {
		l = &lutDCChroma
	}
	size, ok := l.read(br)
	if !ok {
		return 0, ErrInvalid
	}
	if size == 0 {
		return 0, nil
	}
	v := int32(br.read(size))
	if v>>(size-1) == 0 {
		v -= 1<<size - 1
	}
	if size > 8 && !br.marker() {
		return 0, ErrInvalid
	}

	return v, nil
}

func decodeIntraBlock(br *bitReader, g *predGrid, x, y int, luma, coded bool, c *intraCtx, given *int32, out *[64]int32) (bool, error) {
	a, b, cc := g.at(x-1, y), g.at(x-1, y-1), g.at(x, y-1)
	fa, fb, fc := int32(1024), int32(1024), int32(1024)
	if a != nil {
		fa = a.dc
	}
	if b != nil {
		fb = b.dc
	}
	if cc != nil {
		fc = cc.dc
	}
	fromAbove := abs32(fa-fb) < abs32(fb-fc)
	scan := scanZZ
	switch {
	case c.altScan:
		scan = scanV
	case c.acPred && fromAbove:
		scan = scanH
	case c.acPred:
		scan = scanV
	}
	inv := &inverseScans[scan]
	var qf [64]int32
	set := uint64(1)
	pos := 0
	if c.useDCVLC {
		if given != nil {
			qf[0] = *given
		} else {
			v, err := readIntraDC(br, luma)
			if err != nil {
				return false, err
			}
			qf[0] = v
		}
		pos = 1
	}
	if coded {
		for {
			last, run, level, err := readCoefEvent(br, c.mode, 0)
			if err != nil {
				return false, err
			}
			if pos += run; pos >= 64 {
				return false, ErrInvalid
			}
			r := inv[pos]
			qf[r] = max(-2048, min(2047, int32(level)))
			set |= 1 << r
			pos++
			if last {
				break
			}
		}
	}

	scaler := int32(dcScaler(luma, c.qp))
	qp := int32(c.qp)
	if fromAbove {
		qf[0] += divRound(fc, scaler)
		if c.acPred && cc != nil {
			for u := range 7 {
				qf[1+u] = max(-2048, min(2047, qf[1+u]+divRound(cc.row[u]*cc.qp, qp)))
			}
			set |= 0xfe
		}
	} else {
		qf[0] += divRound(fa, scaler)
		if c.acPred && a != nil {
			for v := range 7 {
				qf[8*(1+v)] = max(-2048, min(2047, qf[8*(1+v)]+divRound(a.col[v]*a.qp, qp)))
			}
			set |= 0x0101010101010100
		}
	}
	qf[0] = max(-2048, min(2047, qf[0]))

	*out = [64]int32{}
	dc := max(-2048, min(2047, qf[0]*scaler))
	out[0] = dc
	if c.quantMPEG {
		sum := dc
		for m := set &^ 1; m != 0; m &= m - 1 {
			i := bits.TrailingZeros64(m)
			f := max(-2048, min(2047, qf[i]*int32(c.matrix[i])*qp*2/16))
			out[i] = f
			sum += f
		}
		if c.mismatch && sum&1 == 0 {
			out[63] ^= 1
			set |= 1 << 63
		}
	} else {
		even := 1 - qp&1
		for m := set &^ 1; m != 0; m &= m - 1 {
			i := bits.TrailingZeros64(m)
			if q := qf[i]; q != 0 {
				f := (2*abs32(q)+1)*qp - even
				if q < 0 {
					f = -f
				}
				out[i] = max(-2048, min(2047, f))
			}
		}
	}

	n := &g.cells[y*g.w+x]
	n.gen, n.qp, n.dc = g.gen, qp, out[0]
	for k := range 7 {
		n.row[k] = qf[1+k]
		n.col[k] = qf[8*(1+k)]
	}

	return set == 1, nil
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}

	return v
}

func dequantH263(qf *[64]int32, out *[64]int32, qp int32, intra bool) {
	even := 1 - qp&1
	for i, q := range qf {
		if q == 0 || intra && i == 0 {
			out[i] = 0
			continue
		}
		m := (2*abs32(q)+1)*qp - even
		if q < 0 {
			m = -m
		}
		out[i] = max(-2048, min(2047, m))
	}
}

func dequantMPEG(qf *[64]int32, out *[64]int32, w *[64]uint8, qp int32, intra bool, dc int32, mismatch bool) {
	var sum int32
	for i, q := range qf {
		var f int32
		switch {
		case intra && i == 0:
			f = dc
		case q == 0:
		case intra:
			f = q * int32(w[i]) * qp * 2 / 16
		default:
			s := int32(1)
			if q < 0 {
				s = -1
			}
			f = (2*q + s) * int32(w[i]) * qp / 16
		}
		f = max(-2048, min(2047, f))
		out[i] = f
		sum += f
	}
	if mismatch && sum&1 == 0 {
		out[63] ^= 1
	}
}
