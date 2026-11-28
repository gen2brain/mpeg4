package mpeg4

type mv struct{ x, y int32 }

var lutMVD = newLUT(13, mvdCodes[:])

type mvCell struct {
	v  mv
	ok bool
}

type mvGrid struct {
	w, h  int
	cells []mvCell
}

func (g *mvGrid) init(mbw, mbh int) {
	g.w, g.h = 2*mbw, 2*mbh
	if cap(g.cells) < g.w*g.h {
		g.cells = make([]mvCell, g.w*g.h)
	}
	g.cells = g.cells[:g.w*g.h]
	clear(g.cells)
}

func (g *mvGrid) reset() { clear(g.cells) }

func (g *mvGrid) at(r, c int) (mv, bool) {
	if r < 0 || c < 0 || r >= g.h || c >= g.w {
		return mv{}, false
	}
	cell := g.cells[r*g.w+c]

	return cell.v, cell.ok
}

func (g *mvGrid) set(mbx, mby, blk int, v mv) {
	r, c := 2*mby+blk>>1, 2*mbx+blk&1
	g.cells[r*g.w+c] = mvCell{v, true}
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

func mcHalf(dst []uint8, dstride int, ref *plane, x0, y0 int, m mv, w, h, rnd int, clip bool) {
	ix, iy := x0+int(m.x>>1), y0+int(m.y>>1)
	hx, hy := m.x&1 != 0, m.y&1 != 0
	if clip {
		ix, iy = min(ref.clipW, ix), min(ref.clipH, iy)
		hx, hy = hx && ix != ref.clipW, hy && iy != ref.clipH
	}
	r := int32(rnd)
	inside := ix >= 0 && iy >= 0 && ix+w+1 <= ref.width && iy+h+1 <= ref.height
	for j := range h {
		row := dst[j*dstride : j*dstride+w]
		for i := range row {
			var a, b, c, d int32
			if inside {
				o := (iy+j)*ref.stride + ix + i
				a = int32(ref.pix[o])
				if hx {
					b = int32(ref.pix[o+1])
				}
				if hy {
					c = int32(ref.pix[o+ref.stride])
				}
				if hx && hy {
					d = int32(ref.pix[o+ref.stride+1])
				}
			} else {
				a = ref.fetch(ix+i, iy+j)
				if hx {
					b = ref.fetch(ix+i+1, iy+j)
				}
				if hy {
					c = ref.fetch(ix+i, iy+j+1)
				}
				if hx && hy {
					d = ref.fetch(ix+i+1, iy+j+1)
				}
			}
			switch {
			case hx && hy:
				row[i] = uint8((a + b + c + d + 2 - r) >> 2)
			case hx:
				row[i] = uint8((a + b + 1 - r) >> 1)
			case hy:
				row[i] = uint8((a + c + 1 - r) >> 1)
			default:
				row[i] = uint8(a)
			}
		}
	}
}

func readCoefs(br *bitReader, short bool, pos int, inv *[64]uint8, qf *[64]int32) error {
	for {
		var last bool
		var run, level int
		var err error
		if short {
			last, run, level, err = readShortACEvent(br)
		} else {
			last, run, level, err = readACEvent(br, 1)
		}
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

func decodeInterBlock(br *bitReader, qp int32, altScan, short, quantMPEG bool, matrix *[64]uint8, out *[64]int32) error {
	var qf [64]int32
	inv := &inverseScans[scanZZ]
	if altScan {
		inv = &inverseScans[scanV]
	}
	if err := readCoefs(br, short, 0, inv, &qf); err != nil {
		return err
	}
	if quantMPEG {
		dequantMPEG(&qf, out, matrix, qp, false, 0, true)
	} else {
		dequantH263(&qf, out, qp, false)
	}

	return nil
}

func decodeShortIntraBlock(br *bitReader, coded bool, qp int32, out *[64]int32) error {
	var qf [64]int32
	dc := int32(br.read(8))
	switch dc {
	case 0, 128:
		return ErrInvalid
	case 255:
		dc = 128
	}
	if coded {
		if err := readCoefs(br, true, 1, &inverseScans[scanZZ], &qf); err != nil {
			return err
		}
	}
	dequantH263(&qf, out, qp, true)
	out[0] = 8 * dc

	return nil
}

func qpelTap(s []int32, rc int32) int32 {
	acc := 160*(s[3]+s[4]) - 48*(s[2]+s[5]) + 24*(s[1]+s[6]) - 8*(s[0]+s[7])

	return max(0, min(255, (acc+128-rc)>>8))
}

func mirror(t, size int) int {
	switch {
	case t < 0:
		return -t - 1
	case t >= size:
		return 2*size - 1 - t
	}

	return t
}

func mcQpel(dst []uint8, dstride int, ref *plane, x0, y0 int, m mv, w, h, rnd int, clip bool) {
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
	if fx == 0 && fy == 0 {
		for j := range h {
			row := dst[j*dstride : j*dstride+w]
			for i := range row {
				row[i] = uint8(ref.fetch(ix+i, iy+j))
			}
		}
		return
	}
	rc := int32(rnd)
	w1, h1 := w+1, h+1
	var stage [17][16]int32
	var ext [23]int32
	var half [16]int32
	for r := range h1 {
		for i := range w1 {
			ext[3+i] = ref.fetch(ix+i, iy+r)
		}
		for k := range 3 {
			ext[2-k] = ext[3+k]
			ext[3+w1+k] = ext[3+w1-1-k]
		}
		if fx != 0 {
			for i := range w {
				half[i] = qpelTap(ext[i:i+8], rc)
			}
		}
		st := &stage[r]
		for i := range w {
			switch fx {
			case 0:
				st[i] = ext[i+3]
			case 1:
				st[i] = (ext[i+3] + half[i] + 1 - rc) >> 1
			case 2:
				st[i] = half[i]
			default:
				st[i] = (half[i] + ext[i+4] + 1 - rc) >> 1
			}
		}
	}
	var col [8]int32
	for j := range h {
		row := dst[j*dstride : j*dstride+w]
		for i := range row {
			v := stage[j][i]
			if fy != 0 {
				for k := range 8 {
					col[k] = stage[mirror(j+k-3, h1)][i]
				}
				l := qpelTap(col[:], rc)
				switch fy {
				case 1:
					v = (v + l + 1 - rc) >> 1
				case 2:
					v = l
				default:
					v = (l + stage[j+1][i] + 1 - rc) >> 1
				}
			}
			row[i] = uint8(v)
		}
	}
}
