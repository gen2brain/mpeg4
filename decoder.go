package mpeg4

// Decoder decodes an MPEG-4 Part 2 Visual elementary stream.
type Decoder struct {
	hs    *headerState
	grids [3]predGrid
	cur   *frame
	idct  func(*[64]int32)
}

// NewDecoder returns a decoder; fourcc is the container's codec tag, or empty.
func NewDecoder(fourcc string) *Decoder {
	return &Decoder{hs: newHeaderState(fourcc)}
}

// Decode decodes the headers and VOPs in data and returns the pictures it completes.
func (d *Decoder) Decode(data []byte) ([]*Picture, error) {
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
	if p.codingType != vopI {
		return nil, ErrUnsupported
	}
	mbw, mbh := (v.width+15)/16, (v.height+15)/16
	if d.cur == nil || d.cur.mbw != mbw || d.cur.mbh != mbh {
		d.cur = newFrame(mbw, mbh)
	}
	if err := d.decodeIntraVOP(p, br, d.cur); err != nil {
		return nil, err
	}

	return d.cur.picture(v.width, v.height), nil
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
			var mcbpc int
			for {
				m, ok := lutMCBPCI.read(br)
				if !ok {
					return ErrInvalid
				}
				if m>>2 != mbStuffing {
					mcbpc = m
					break
				}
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
