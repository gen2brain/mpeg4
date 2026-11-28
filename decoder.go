package mpeg4

// Decoder decodes an MPEG-4 Part 2 Visual elementary stream.
type Decoder struct {
	hs       *headerState
	grids    [3]predGrid
	mvs      mvGrid
	past     *frame
	future   *frame
	bframe   *frame
	spare    *frame
	dp       []dpMB
	pending  bool
	coded    int
	notCoded int
	dropped  int
	timeBase int64
	lastBase int64
	idct     func(*[64]int32)
}

// NewDecoder returns a decoder; fourcc is the container's codec tag, or empty.
func NewDecoder(fourcc string) *Decoder {
	return &Decoder{hs: newHeaderState(fourcc)}
}

// Decode decodes the headers and VOPs in data and returns the pictures it completes.
func (d *Decoder) Decode(data []byte) ([]*Picture, error) {
	if isShortHeader(data) {
		return d.decodeShort(data)
	}
	var pics []*Picture
	for _, u := range splitUnits(data) {
		p, br, err := d.hs.unit(u)
		if err != nil {
			return pics, err
		}
		if p == nil {
			continue
		}
		t := d.vopTime(p)
		if !p.coded {
			d.notCoded++
			continue
		}
		d.coded++
		if pics, err = d.decodeVOP(p, br, t, pics); err != nil {
			return pics, err
		}
	}

	return pics, nil
}

// Flush returns the picture held back for reordering, if any.
func (d *Decoder) Flush() []*Picture {
	if !d.pending || d.future == nil {
		return nil
	}
	d.pending = false

	return []*Picture{d.future.picture()}
}

func (d *Decoder) reset() {
	d.past, d.future, d.pending = nil, nil, false
}

func (d *Decoder) decodeShort(data []byte) ([]*Picture, error) {
	var pics []*Picture
	for _, b := range splitPictures(data) {
		var br bitReader
		br.init(b)
		p, format, err := parseShortHeader(&br)
		if err != nil {
			return pics, err
		}
		d.hs.vol = shortVOL(format)
		d.coded++
		if pics, err = d.decodeVOP(p, &br, d.vopTime(p), pics); err != nil {
			return pics, err
		}
	}

	return pics, nil
}

func (d *Decoder) selectIDCT() func(*[64]int32) {
	if d.idct != nil {
		return d.idct
	}
	if d.hs.quirks.xvidIDCT() {
		return idctXvid
	}

	return idctIslow
}

func (d *Decoder) vopTime(p *vop) int64 {
	res := int64(d.hs.vol.timeRes)
	if p.codingType == vopB {
		return (d.lastBase+int64(p.moduloTime))*res + int64(p.timeInc)
	}
	if d.hs.govPending {
		d.timeBase, d.hs.govPending = d.hs.govTime, false
	}
	d.lastBase = d.timeBase
	d.timeBase += int64(p.moduloTime)

	return d.timeBase*res + int64(p.timeInc)
}

func (d *Decoder) decodeVOP(p *vop, br *bitReader, t int64, pics []*Picture) ([]*Picture, error) {
	v := d.hs.vol
	mbw, mbh := (v.width+15)/16, (v.height+15)/16
	if d.future != nil && (d.future.mbw != mbw || d.future.mbh != mbh) {
		pics = append(pics, d.Flush()...)
		d.past, d.future, d.bframe, d.spare = nil, nil, nil, nil
	}
	if p.codingType == vopB {
		if d.past == nil {
			d.dropped++
			return pics, nil
		}
		if d.bframe == nil {
			d.bframe = newFrame(mbw, mbh)
		}
		cur := d.bframe
		cur.width, cur.height, cur.time = v.width, v.height, t
		cur.parW, cur.parH = v.parW, v.parH
		if err := d.decodeBVOP(p, br, cur, d.past, d.future); err != nil {
			return pics, err
		}

		return append(pics, cur.picture()), nil
	}
	if d.spare == nil {
		d.spare = newFrame(mbw, mbh)
	}
	cur := d.spare
	cur.width, cur.height, cur.time = v.width, v.height, t
	cur.parW, cur.parH = v.parW, v.parH
	var err error
	switch {
	case v.partitioned && (p.codingType == vopI || d.future != nil && (p.codingType == vopP || p.codingType == vopS && v.sprite == spriteGMC)):
		err = d.decodePartitioned(p, br, cur, d.future)
	case v.shortHeader && (p.codingType == vopI || d.future != nil):
		err = d.decodeShortVOP(p, br, cur, d.future)
	case p.codingType == vopI:
		err = d.decodeIntraVOP(p, br, cur)
	case (p.codingType == vopP || p.codingType == vopS && v.sprite == spriteGMC) && d.future != nil && v.obmcDisable:
		err = d.decodePVOP(p, br, cur, d.future)
	case p.codingType != vopI && d.future == nil:
		err = ErrInvalid
	default:
		err = ErrUnsupported
	}
	if err != nil {
		return pics, err
	}
	d.spare, d.past, d.future = d.past, d.future, cur
	if v.shortHeader {
		return append(pics, cur.picture()), nil
	}
	if d.pending && d.past != nil {
		pics = append(pics, d.past.picture())
	}
	d.pending = true

	return pics, nil
}

func (f *frame) planes(w, h int) [3]plane {
	lw, lh, cw, ch := 16*f.mbw, 16*f.mbh, 8*f.mbw, 8*f.mbh

	return [3]plane{{f.y, f.strideY, lw, lh, w, h, nil, 0}, {f.cb, f.strideC, cw, ch, w >> 1, h >> 1, nil, 0}, {f.cr, f.strideC, cw, ch, w >> 1, h >> 1, nil, 0}}
}

func (d *Decoder) decodePVOP(p *vop, br *bitReader, f, ref *frame) error {
	v := d.hs.vol
	d.grids[0].init(2*f.mbw, 2*f.mbh)
	d.grids[1].init(f.mbw, f.mbh)
	d.grids[2].init(f.mbw, f.mbh)
	d.mvs.init(f.mbw, f.mbh)
	idct := d.selectIDCT()
	intraM, interM := defaultIntraMatrix, defaultInterMatrix
	if v.loadIntra {
		intraM = rasterMatrix(&v.intraMat)
	}
	if v.loadInter {
		interM = rasterMatrix(&v.interMat)
	}
	c := intraCtx{qp: p.quant, altScan: p.altScan, quantMPEG: v.quantType, matrix: &intraM, mismatch: true}
	refs := ref.planes(v.width, v.height)
	var gmc *warp
	if p.codingType == vopS {
		gmc = newWarp(v, p)
	}
	thr := p.intraDCThr
	var blk [64]int32
	var predY [256]uint8
	var predC [2][64]uint8
	first := true
	for mby := range f.mbh {
		for mbx := range f.mbw {
			if idx := mby*f.mbw + mbx; idx > 0 && !v.resyncDisable && packetFollows(br, p) {
				first = true
				qp, t, err := readPacketHeader(br, v, p, f.mbw*f.mbh, idx, idx)
				if err != nil {
					return err
				}
				c.qp, thr = qp, t
				for i := range d.grids {
					d.grids[i].reset()
				}
				d.mvs.reset()
			}
			mcbpc, skipped, err := readMCBPCP(br)
			if err != nil {
				return err
			}
			dcQP, firstMB := c.qp, first
			first = false
			info := &f.info[mby*f.mbw+mbx]
			*info = mbInfo{}
			if skipped && gmc != nil {
				m := gmc.averageMV(mbx, mby, v.quarterSample, p.fcodeFwd)
				d.mvs.setMB(mbx, mby, m)
				info.mvs = [4]mv{m, m, m, m}
				gmc.predictMB(&refs, mbx, mby, p.rounding, &predY, &predC)
				f.putPrediction(mbx, mby, &predY, &predC)
				continue
			}
			if skipped {
				info.skipped = true
				d.mvs.setMB(mbx, mby, mv{})
				f.predictMB(&refs, mbx, mby, []mv{{}}, p.rounding, v.quarterSample, &predY, &predC)
				f.putPrediction(mbx, mby, &predY, &predC)
				continue
			}
			mbType := mcbpc >> 2
			intra := mbType == mbIntra || mbType == mbIntraQ
			mcsel := gmc != nil && (mbType == mbInter || mbType == mbInterQ) && br.bit()
			if intra {
				c.acPred = br.bit()
			}
			cbpy, ok := lutCBPY.read(br)
			if !ok {
				return ErrInvalid
			}
			if !intra {
				cbpy = 15 - cbpy
			}
			if mbType == mbIntraQ || mbType == mbInterQ {
				c.qp = max(1, min(31, c.qp+dquantDeltas[br.read(2)]))
			}
			if firstMB {
				dcQP = c.qp
			}
			cbp := cbpy<<2 | mcbpc&3
			var fieldDCT, fieldPred bool
			if v.interlaced {
				fieldDCT = (intra || cbp != 0) && br.bit()
				if fieldPred = (mbType == mbInter || mbType == mbInterQ) && !mcsel && br.bit(); fieldPred {
					info.fsel = [2]bool{br.bit(), br.bit()}
				}
			}
			if intra {
				d.mvs.setMB(mbx, mby, mv{})
				c.useDCVLC = useIntraDCVLC(thr, dcQP)
				for i := range 6 {
					x, y := blockPosition(mbx, mby, i)
					g := &d.grids[0]
					if i >= 4 {
						g = &d.grids[i-3]
					}
					if err := decodeIntraBlock(br, g, x, y, i < 4, cbp>>(5-i)&1 != 0, &c, nil, &blk); err != nil {
						return err
					}
					idct(&blk)
					f.putIntraBlock(i, mbx, mby, fieldDCT, &blk)
				}
				continue
			}
			var mvs [4]mv
			n := 1
			if mbType == mbInter4V {
				n = 4
			}
			if mcsel {
				n = 0
				m := gmc.averageMV(mbx, mby, v.quarterSample, p.fcodeFwd)
				d.mvs.setMB(mbx, mby, m)
				mvs = [4]mv{m, m, m, m}
			}
			if fieldPred {
				n = 0
				pred := d.mvs.predict(mbx, mby, 0)
				for k := range 2 {
					x, err := readMVComponent(br, p.fcodeFwd, pred.x)
					if err != nil {
						return err
					}
					y, err := readMVComponent(br, p.fcodeFwd, pred.y/2)
					if err != nil {
						return err
					}
					info.fmv[k] = mv{x, y}
				}
				info.field = true
				m := mv{div2Round(info.fmv[0].x + info.fmv[1].x), info.fmv[0].y + info.fmv[1].y}
				d.mvs.setMB(mbx, mby, m)
				mvs = [4]mv{m, m, m, m}
			}
			for i := range n {
				m, err := readMV(br, p.fcodeFwd, d.mvs.predict(mbx, mby, i))
				if err != nil {
					return err
				}
				mvs[i] = m
				if n == 1 {
					d.mvs.setMB(mbx, mby, m)
				} else {
					d.mvs.set(mbx, mby, i, m)
				}
			}
			info.four = n == 4
			if n == 1 {
				mvs[1], mvs[2], mvs[3] = mvs[0], mvs[0], mvs[0]
			}
			info.mvs = mvs
			switch {
			case mcsel:
				gmc.predictMB(&refs, mbx, mby, p.rounding, &predY, &predC)
			case fieldPred:
				f.predictField(&refs, mbx, mby, info.fmv, info.fsel, p.rounding, v.quarterSample, &predY, &predC)
			default:
				f.predictMB(&refs, mbx, mby, mvs[:n], p.rounding, v.quarterSample, &predY, &predC)
			}
			f.putPrediction(mbx, mby, &predY, &predC)
			for i := range 6 {
				if cbp>>(5-i)&1 == 0 {
					continue
				}
				if err := decodeInterBlock(br, int32(c.qp), p.altScan, coefMPEG4, v.quantType, &interM, &blk); err != nil {
					return err
				}
				idct(&blk)
				f.addBlock(i, mbx, mby, fieldDCT, &blk)
			}
			if br.overrun() {
				return ErrInvalid
			}
		}
	}

	return nil
}

func (d *Decoder) decodeIntraVOP(p *vop, br *bitReader, f *frame) error {
	v := d.hs.vol
	d.grids[0].init(2*f.mbw, 2*f.mbh)
	d.grids[1].init(f.mbw, f.mbh)
	d.grids[2].init(f.mbw, f.mbh)
	clear(f.info)
	idct := d.selectIDCT()
	matrix := defaultIntraMatrix
	if v.loadIntra {
		matrix = rasterMatrix(&v.intraMat)
	}
	c := intraCtx{qp: p.quant, altScan: p.altScan, quantMPEG: v.quantType, matrix: &matrix, mismatch: true}
	var blk [64]int32
	thr := p.intraDCThr
	first := true
	for mby := range f.mbh {
		for mbx := range f.mbw {
			if idx := mby*f.mbw + mbx; idx > 0 && !v.resyncDisable && packetFollows(br, p) {
				first = true
				qp, t, err := readPacketHeader(br, v, p, f.mbw*f.mbh, idx, idx)
				if err != nil {
					return err
				}
				c.qp, thr = qp, t
				for i := range d.grids {
					d.grids[i].reset()
				}
			}
			mcbpc, err := readMCBPCI(br)
			if err != nil {
				return err
			}
			c.acPred = br.bit()
			cbpy, ok := lutCBPY.read(br)
			if !ok {
				return ErrInvalid
			}
			dcQP := c.qp
			if mcbpc>>2 == mbIntraQ {
				c.qp = max(1, min(31, c.qp+dquantDeltas[br.read(2)]))
			}
			if first {
				dcQP, first = c.qp, false
			}
			fieldDCT := v.interlaced && br.bit()
			c.useDCVLC = useIntraDCVLC(thr, dcQP)
			cbp := cbpy<<2 | mcbpc&3
			for i := range 6 {
				x, y := blockPosition(mbx, mby, i)
				g := &d.grids[0]
				if i >= 4 {
					g = &d.grids[i-3]
				}
				if err := decodeIntraBlock(br, g, x, y, i < 4, cbp>>(5-i)&1 != 0, &c, nil, &blk); err != nil {
					return err
				}
				idct(&blk)
				f.putIntraBlock(i, mbx, mby, fieldDCT, &blk)
			}
			if br.overrun() {
				return ErrInvalid
			}
		}
	}

	return nil
}

func readMCBPCI(br *bitReader) (int, error) {
	for {
		m, ok := lutMCBPCI.read(br)
		if !ok {
			return 0, ErrInvalid
		}
		if m>>2 != mbStuffing {
			return m, nil
		}
	}
}

func readMCBPCP(br *bitReader) (mcbpc int, skipped bool, err error) {
	for {
		if br.bit() {
			return 0, true, nil
		}
		m, ok := lutMCBPCP.read(br)
		if !ok {
			return 0, false, ErrInvalid
		}
		if m>>2 != mbStuffing {
			return m, false, nil
		}
	}
}

func gobFollows(br *bitReader) bool {
	probe := *br
	for probe.peek(17) != 1 {
		if probe.pos&7 == 0 || probe.bit() {
			return false
		}
	}
	*br = probe

	return true
}

func (d *Decoder) decodeShortVOP(p *vop, br *bitReader, f, ref *frame) error {
	v := d.hs.vol
	d.mvs.init(f.mbw, f.mbh)
	clear(f.info)
	idct := d.selectIDCT()
	var refs [3]plane
	if ref != nil {
		refs = ref.planes(v.width, v.height)
	}
	gobRows := max(1, f.mbh/18)
	qp := int32(p.quant)
	var blk [64]int32
	var predY [256]uint8
	var predC [2][64]uint8
	for mby := range f.mbh {
		if gob := mby / gobRows; mby > 0 && mby%gobRows == 0 && gobFollows(br) {
			br.skip(17)
			if int(br.read(5)) != gob {
				return ErrInvalid
			}
			br.skip(2)
			if qp = int32(br.read(5)); qp == 0 {
				return ErrInvalid
			}
			d.mvs.reset()
		}
		for mbx := range f.mbw {
			var mcbpc int
			var err error
			if p.codingType == vopP {
				var skipped bool
				if mcbpc, skipped, err = readMCBPCP(br); err != nil {
					return err
				}
				if skipped {
					d.mvs.setMB(mbx, mby, mv{})
					f.predictMB(&refs, mbx, mby, []mv{{}}, 0, false, &predY, &predC)
					f.putPrediction(mbx, mby, &predY, &predC)
					continue
				}
			} else if mcbpc, err = readMCBPCI(br); err != nil {
				return err
			}
			mbType := mcbpc >> 2
			if mbType == mbInter4V {
				return ErrInvalid
			}
			intra := mbType == mbIntra || mbType == mbIntraQ
			cbpy, ok := lutCBPY.read(br)
			if !ok {
				return ErrInvalid
			}
			if !intra {
				cbpy = 15 - cbpy
			}
			if mbType == mbIntraQ || mbType == mbInterQ {
				qp = max(1, min(31, qp+int32(dquantDeltas[br.read(2)])))
			}
			cbp := cbpy<<2 | mcbpc&3
			if intra {
				d.mvs.setMB(mbx, mby, mv{})
				for i := range 6 {
					if err := decodeShortIntraBlock(br, cbp>>(5-i)&1 != 0, qp, &blk); err != nil {
						return err
					}
					idct(&blk)
					f.putIntraBlock(i, mbx, mby, false, &blk)
				}
				if br.overrun() {
					return ErrInvalid
				}
				continue
			}
			m, err := readMV(br, 1, d.mvs.predict(mbx, mby, 0))
			if err != nil {
				return err
			}
			d.mvs.setMB(mbx, mby, m)
			f.predictMB(&refs, mbx, mby, []mv{m}, 0, false, &predY, &predC)
			f.putPrediction(mbx, mby, &predY, &predC)
			for i := range 6 {
				if cbp>>(5-i)&1 == 0 {
					continue
				}
				if err := decodeInterBlock(br, qp, false, coefShort, false, nil, &blk); err != nil {
					return err
				}
				idct(&blk)
				f.addBlock(i, mbx, mby, false, &blk)
			}
			if br.overrun() {
				return ErrInvalid
			}
		}
	}

	return nil
}

func readBMBType(br *bitReader) (int, error) {
	for n := range 4 {
		if br.bit() {
			return n, nil
		}
	}

	return 0, ErrInvalid
}

const (
	bDirect = iota
	bInterpolated
	bBackward
	bForward
)

func directMV(col, delta mv, trb, trd int32) (f, b mv) {
	f = mv{trb*col.x/trd + delta.x, trb*col.y/trd + delta.y}
	b = mv{f.x - col.x, f.y - col.y}
	if delta.x == 0 {
		b.x = (trb - trd) * col.x / trd
	}
	if delta.y == 0 {
		b.y = (trb - trd) * col.y / trd
	}

	return f, b
}

func (d *Decoder) decodeBVOP(p *vop, br *bitReader, f, past, future *frame) error {
	v := d.hs.vol
	idct := d.selectIDCT()
	interM := defaultInterMatrix
	if v.loadInter {
		interM = rasterMatrix(&v.interMat)
	}
	pastRefs, futureRefs := past.planes(past.width, past.height), future.planes(future.width, future.height)
	trb, trd := int32(f.time-past.time), int32(future.time-past.time)
	qp := p.quant
	var blk [64]int32
	var predY, backY [256]uint8
	var predC, backC [2][64]uint8
	lastCoded := -1
	for mby := range f.mbh {
		var pf, pb [2]mv
		for mbx := range f.mbw {
			idx := mby*f.mbw + mbx
			col := &future.info[idx]
			if col.skipped {
				f.predictMB(&pastRefs, mbx, mby, []mv{{}}, 0, v.quarterSample, &predY, &predC)
				f.putPrediction(mbx, mby, &predY, &predC)
				continue
			}
			for idx > 0 && !v.resyncDisable && packetFollows(br, p) {
				q, _, err := readPacketHeader(br, v, p, f.mbw*f.mbh, lastCoded+1, idx)
				if err != nil {
					return err
				}
				qp, pf, pb = q, [2]mv{}, [2]mv{}
			}
			lastCoded = idx
			mbType, cbp, typed := bDirect, 0, false
			if !br.bit() {
				typed = true
				coded := !br.bit()
				var err error
				if mbType, err = readBMBType(br); err != nil {
					return err
				}
				if coded {
					cbp = int(br.read(6))
				}
				if mbType != bDirect && cbp != 0 && br.bit() {
					qp = max(1, min(31, qp+4*int(br.read(1))-2))
				}
			}
			var fieldDCT, fieldPred bool
			var selF, selB [2]bool
			if v.interlaced {
				fieldDCT = cbp != 0 && br.bit()
				if fieldPred = mbType != bDirect && br.bit(); fieldPred {
					if mbType != bBackward {
						selF = [2]bool{br.bit(), br.bit()}
					}
					if mbType != bForward {
						selB = [2]bool{br.bit(), br.bit()}
					}
				}
			}
			var err error
			var mf, mb [2]mv
			if mbType == bForward || mbType == bInterpolated {
				if mf, err = readBMV(br, p.fcodeFwd, &pf, fieldPred); err != nil {
					return err
				}
			}
			if mbType == bBackward || mbType == bInterpolated {
				if mb, err = readBMV(br, p.fcodeBwd, &pb, fieldPred); err != nil {
					return err
				}
			}
			predict := func(refs *[3]plane, m [2]mv, sel [2]bool, y *[256]uint8, c *[2][64]uint8) {
				if fieldPred {
					f.predictField(refs, mbx, mby, m, sel, 0, v.quarterSample, y, c)
				} else {
					f.predictMB(refs, mbx, mby, m[:1], 0, v.quarterSample, y, c)
				}
			}
			switch mbType {
			case bForward:
				predict(&pastRefs, mf, selF, &predY, &predC)
			case bBackward:
				predict(&futureRefs, mb, selB, &predY, &predC)
			case bInterpolated:
				predict(&pastRefs, mf, selF, &predY, &predC)
				predict(&futureRefs, mb, selB, &backY, &backC)
			default:
				var delta mv
				if typed {
					if delta, err = readMV(br, 1, mv{}); err != nil {
						return err
					}
				}
				if trd <= 0 || trb < 0 || trb > trd {
					return ErrInvalid
				}
				if col.field {
					var fw, bw [2]mv
					for k := range 2 {
						tb, td := fieldTimes(trb, trd, k, col.fsel[k], p.topFieldFirst)
						fw[k], bw[k] = directMV(col.fmv[k], delta, tb, td)
					}
					f.predictField(&pastRefs, mbx, mby, fw, col.fsel, 0, v.quarterSample, &predY, &predC)
					f.predictField(&futureRefs, mbx, mby, bw, [2]bool{false, true}, 0, v.quarterSample, &backY, &backC)
					break
				}
				var fw, bw [4]mv
				for k := range 4 {
					fw[k], bw[k] = directMV(col.mvs[k], delta, trb, trd)
				}
				n := 1
				if col.four || v.quarterSample {
					n = 4
				}
				f.predictMB(&pastRefs, mbx, mby, fw[:n], 0, v.quarterSample, &predY, &predC)
				f.predictMB(&futureRefs, mbx, mby, bw[:n], 0, v.quarterSample, &backY, &backC)
			}
			if mbType == bInterpolated || mbType == bDirect {
				average(predY[:], backY[:])
				average(predC[0][:], backC[0][:])
				average(predC[1][:], backC[1][:])
			}
			f.putPrediction(mbx, mby, &predY, &predC)
			for i := range 6 {
				if cbp>>(5-i)&1 == 0 {
					continue
				}
				if err := decodeInterBlock(br, int32(qp), p.altScan, coefMPEG4, v.quantType, &interM, &blk); err != nil {
					return err
				}
				idct(&blk)
				f.addBlock(i, mbx, mby, fieldDCT, &blk)
			}
			if br.overrun() {
				return ErrInvalid
			}
		}
	}

	return nil
}

func readBMV(br *bitReader, fcode int, pmv *[2]mv, field bool) ([2]mv, error) {
	if !field {
		m, err := readMV(br, fcode, pmv[0])
		*pmv = [2]mv{m, m}
		return *pmv, err
	}
	var out [2]mv
	for k := range 2 {
		x, err := readMVComponent(br, fcode, pmv[k].x)
		if err != nil {
			return out, err
		}
		y, err := readMVComponent(br, fcode, pmv[k].y/2)
		if err != nil {
			return out, err
		}
		out[k] = mv{x, y}
		pmv[k] = mv{x, 2 * y}
	}

	return out, nil
}

func fieldTimes(trb, trd int32, k int, sel, tff bool) (int32, int32) {
	var delta int32
	switch {
	case k == 0 && sel && tff:
		delta = -1
	case k == 0 && sel:
		delta = 1
	case k == 1 && !sel && tff:
		delta = 1
	case k == 1 && !sel:
		delta = -1
	}

	return 2*trb + delta, 2*trd + delta
}
