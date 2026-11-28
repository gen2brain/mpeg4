package mpeg4

// Decoder decodes an MPEG-4 Part 2 Visual elementary stream.
type Decoder struct {
	hs    *headerState
	grids [3]predGrid
	mvs   mvGrid
	cur   *frame
	ref   *frame
	spare *frame
	idct  func(*[64]int32)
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
		if p == nil || !p.coded {
			continue
		}
		pic, err := d.decodeVOP(p, br)
		if err != nil {
			return pics, err
		}
		pics = append(pics, pic)
	}

	return pics, nil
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
		pic, err := d.decodeVOP(p, &br)
		if err != nil {
			return pics, err
		}
		pics = append(pics, pic)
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

func (d *Decoder) decodeVOP(p *vop, br *bitReader) (*Picture, error) {
	v := d.hs.vol
	mbw, mbh := (v.width+15)/16, (v.height+15)/16
	if d.ref != nil && (d.ref.mbw != mbw || d.ref.mbh != mbh) {
		d.ref, d.spare = nil, nil
	}
	if d.spare == nil || d.spare.mbw != mbw || d.spare.mbh != mbh {
		d.spare = newFrame(mbw, mbh)
	}
	cur := d.spare
	var err error
	switch {
	case v.shortHeader && (p.codingType == vopI || d.ref != nil):
		err = d.decodeShortVOP(p, br, cur, d.ref)
	case p.codingType == vopI:
		err = d.decodeIntraVOP(p, br, cur)
	case p.codingType == vopP && d.ref != nil && !v.interlaced && !v.quarterSample && v.obmcDisable:
		err = d.decodePVOP(p, br, cur, d.ref)
	case p.codingType == vopP && d.ref == nil:
		err = ErrInvalid
	default:
		err = ErrUnsupported
	}
	if err != nil {
		return nil, err
	}
	d.spare, d.ref, d.cur = d.ref, cur, cur

	return cur.picture(v.width, v.height), nil
}

func (f *frame) planes(w, h int) [3]plane {
	lw, lh, cw, ch := 16*f.mbw, 16*f.mbh, 8*f.mbw, 8*f.mbh

	return [3]plane{{f.y, f.strideY, lw, lh, w, h}, {f.cb, f.strideC, cw, ch, w >> 1, h >> 1}, {f.cr, f.strideC, cw, ch, w >> 1, h >> 1}}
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
	thr := p.intraDCThr
	var blk [64]int32
	var predY [256]uint8
	var predC [2][64]uint8
	for mby := range f.mbh {
		for mbx := range f.mbw {
			if idx := mby*f.mbw + mbx; idx > 0 && !v.resyncDisable && packetFollows(br, p) {
				qp, t, err := readPacketHeader(br, v, p, f.mbw*f.mbh, idx)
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
			if skipped {
				d.mvs.setMB(mbx, mby, mv{})
				f.predictMB(&refs, mbx, mby, []mv{{}}, p.rounding, &predY, &predC)
				f.putPrediction(mbx, mby, &predY, &predC)
				continue
			}
			mbType := mcbpc >> 2
			intra := mbType == mbIntra || mbType == mbIntraQ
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
			cbp := cbpy<<2 | mcbpc&3
			if intra {
				d.mvs.setMB(mbx, mby, mv{})
				c.useDCVLC = useIntraDCVLC(thr, c.qp)
				for i := range 6 {
					x, y := blockPosition(mbx, mby, i)
					g := &d.grids[0]
					if i >= 4 {
						g = &d.grids[i-3]
					}
					if err := decodeIntraBlock(br, g, x, y, i < 4, cbp>>(5-i)&1 != 0, &c, &blk); err != nil {
						return err
					}
					idct(&blk)
					f.putIntraBlock(i, mbx, mby, false, &blk)
				}
				continue
			}
			var mvs [4]mv
			n := 1
			if mbType == mbInter4V {
				n = 4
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
			f.predictMB(&refs, mbx, mby, mvs[:n], p.rounding, &predY, &predC)
			f.putPrediction(mbx, mby, &predY, &predC)
			for i := range 6 {
				if cbp>>(5-i)&1 == 0 {
					continue
				}
				if err := decodeInterBlock(br, int32(c.qp), p.altScan, false, v.quantType, &interM, &blk); err != nil {
					return err
				}
				idct(&blk)
				f.addBlock(i, mbx, mby, &blk)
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
	idct := d.selectIDCT()
	matrix := defaultIntraMatrix
	if v.loadIntra {
		matrix = rasterMatrix(&v.intraMat)
	}
	c := intraCtx{qp: p.quant, altScan: p.altScan, quantMPEG: v.quantType, matrix: &matrix, mismatch: true}
	var blk [64]int32
	thr := p.intraDCThr
	for mby := range f.mbh {
		for mbx := range f.mbw {
			if idx := mby*f.mbw + mbx; idx > 0 && !v.resyncDisable && packetFollows(br, p) {
				qp, t, err := readPacketHeader(br, v, p, f.mbw*f.mbh, idx)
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
			if mcbpc>>2 == mbIntraQ {
				c.qp = max(1, min(31, c.qp+dquantDeltas[br.read(2)]))
			}
			fieldDCT := v.interlaced && br.bit()
			c.useDCVLC = useIntraDCVLC(thr, c.qp)
			cbp := cbpy<<2 | mcbpc&3
			for i := range 6 {
				x, y := blockPosition(mbx, mby, i)
				g := &d.grids[0]
				if i >= 4 {
					g = &d.grids[i-3]
				}
				if err := decodeIntraBlock(br, g, x, y, i < 4, cbp>>(5-i)&1 != 0, &c, &blk); err != nil {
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
					f.predictMB(&refs, mbx, mby, []mv{{}}, 0, &predY, &predC)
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
			f.predictMB(&refs, mbx, mby, []mv{m}, 0, &predY, &predC)
			f.putPrediction(mbx, mby, &predY, &predC)
			for i := range 6 {
				if cbp>>(5-i)&1 == 0 {
					continue
				}
				if err := decodeInterBlock(br, qp, false, true, false, nil, &blk); err != nil {
					return err
				}
				idct(&blk)
				f.addBlock(i, mbx, mby, &blk)
			}
			if br.overrun() {
				return ErrInvalid
			}
		}
	}

	return nil
}
