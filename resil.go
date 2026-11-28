package mpeg4

func resyncLen(p *vop) int {
	switch p.codingType {
	case vopI:
		return 17
	case vopB:
		return max(16+max(p.fcodeFwd, p.fcodeBwd, 1), 18)
	}

	return 16 + max(p.fcodeFwd, 1)
}

func stuffingBits(br *bitReader) int {
	return 8 - br.pos&7
}

func packetFollows(br *bitReader, p *vop) bool {
	n := stuffingBits(br)
	if br.peek(n) != 1<<(n-1)-1 {
		return false
	}
	m := resyncLen(p)
	probe := *br
	probe.skip(n)

	return probe.bitsLeft() >= m && probe.peek(m) == 1
}

func mbNumberBits(total int) int {
	n := 1
	for 1<<n < total {
		n++
	}

	return n
}

func readPacketHeader(br *bitReader, v *vol, p *vop, total, first, last int) (qp, thr int, err error) {
	br.skip(stuffingBits(br))
	br.skip(resyncLen(p))
	if mb := int(br.read(mbNumberBits(total))); mb < first || mb > last {
		return 0, 0, ErrInvalid
	}
	if qp = int(br.read(v.quantPrecision)); qp == 0 {
		return 0, 0, ErrInvalid
	}
	thr = p.intraDCThr
	if br.bit() {
		for br.bit() {
			if br.overrun() {
				return 0, 0, ErrInvalid
			}
		}
		if !br.marker() {
			return 0, 0, ErrInvalid
		}
		br.skip(v.timeBits)
		if !br.marker() {
			return 0, 0, ErrInvalid
		}
		ct := int(br.read(2))
		thr = int(br.read(3))
		if ct == vopS && v.sprite == spriteGMC {
			for range 2 * v.warpPoints {
				if _, err := readWarpingMV(br); err != nil {
					return 0, 0, err
				}
			}
		}
		if v.reducedRes && (ct == vopI || ct == vopP) && br.bit() {
			return 0, 0, ErrUnsupported
		}
		if ct != vopI && br.read(3) == 0 {
			return 0, 0, ErrInvalid
		}
		if ct == vopB && br.read(3) == 0 {
			return 0, 0, ErrInvalid
		}
	}
	if br.overrun() {
		return 0, 0, ErrInvalid
	}

	return qp, thr, nil
}

const (
	dcMarker     = 0b110_1011_0000_0000_0001
	motionMarker = 0b1_1111_0000_0000_0001
)

type dpMB struct {
	skipped  bool
	mbType   int
	cbp      int
	mcsel    bool
	acPred   bool
	qp       int
	useDCVLC bool
	dc       [6]int32
	mvs      [4]mv
	n        int
}

func (d *Decoder) decodePartitioned(p *vop, br *bitReader, f, ref *frame) error {
	v := d.hs.vol
	if v.interlaced {
		return ErrUnsupported
	}
	intraVOP := p.codingType == vopI
	d.grids[0].init(2*f.mbw, 2*f.mbh)
	d.grids[1].init(f.mbw, f.mbh)
	d.grids[2].init(f.mbw, f.mbh)
	d.mvs.init(f.mbw, f.mbh)
	clear(f.info)
	idct := d.selectIDCT()
	intraM, interM := defaultIntraMatrix, defaultInterMatrix
	if v.loadIntra {
		intraM = rasterMatrix(&v.intraMat)
	}
	if v.loadInter {
		interM = rasterMatrix(&v.interMat)
	}
	mode := coefMPEG4
	if v.rvlc {
		mode = coefRVLC
	}
	var refs [3]plane
	if ref != nil {
		refs = ref.planes(v.width, v.height)
	}
	var gmc *warp
	if p.codingType == vopS {
		gmc = newWarp(v, p)
	}
	marker, markerLen := uint32(motionMarker), 17
	if intraVOP {
		marker, markerLen = dcMarker, 19
	}
	total := f.mbw * f.mbh
	if cap(d.dp) < total {
		d.dp = make([]dpMB, total)
	}
	mbs := d.dp[:total]
	qp, thr := p.quant, p.intraDCThr
	var blk [64]int32
	var predY [256]uint8
	var predC [2][64]uint8
	for start := 0; start < total; {
		if start > 0 {
			if !packetFollows(br, p) {
				return ErrInvalid
			}
			q, t, err := readPacketHeader(br, v, p, total, start, start)
			if err != nil {
				return err
			}
			qp, thr = q, t
			for i := range d.grids {
				d.grids[i].reset()
			}
			d.mvs.reset()
		}
		end := start
		for br.peek(markerLen) != marker {
			if end >= total || br.overrun() {
				return ErrInvalid
			}
			mb := &mbs[end]
			*mb = dpMB{}
			mbx, mby := end%f.mbw, end/f.mbw
			info := &f.info[end]
			end++
			if intraVOP {
				mcbpc, err := readMCBPCI(br)
				if err != nil {
					return err
				}
				mb.mbType, mb.cbp = mcbpc>>2, mcbpc&3
				dcQP := qp
				if mb.mbType == mbIntraQ {
					qp = max(1, min(31, qp+dquantDeltas[br.read(2)]))
				}
				if end == start+1 {
					dcQP = qp
				}
				mb.qp, mb.useDCVLC = qp, useIntraDCVLC(thr, dcQP)
				if mb.useDCVLC {
					for k := range 6 {
						if mb.dc[k], err = readIntraDC(br, k < 4); err != nil {
							return err
						}
					}
				}
				continue
			}
			mcbpc, skipped, err := readMCBPCP(br)
			if err != nil {
				return err
			}
			if skipped {
				mb.skipped = true
				if gmc != nil {
					m := gmc.averageMV(mbx, mby, v.quarterSample, p.fcodeFwd)
					d.mvs.setMB(mbx, mby, m)
					info.mvs = [4]mv{m, m, m, m}
				} else {
					info.skipped = true
					d.mvs.setMB(mbx, mby, mv{})
				}
				continue
			}
			mb.mbType, mb.cbp = mcbpc>>2, mcbpc&3
			switch {
			case mb.mbType == mbIntra || mb.mbType == mbIntraQ:
				d.mvs.setMB(mbx, mby, mv{})
				continue
			case gmc != nil && mb.mbType != mbInter4V && br.bit():
				mb.mcsel = true
				m := gmc.averageMV(mbx, mby, v.quarterSample, p.fcodeFwd)
				d.mvs.setMB(mbx, mby, m)
				mb.mvs = [4]mv{m, m, m, m}
				info.mvs = mb.mvs
				continue
			}
			mb.n = 1
			if mb.mbType == mbInter4V {
				mb.n = 4
			}
			for i := range mb.n {
				m, err := readMV(br, p.fcodeFwd, d.mvs.predict(mbx, mby, i))
				if err != nil {
					return err
				}
				mb.mvs[i] = m
				if mb.n == 1 {
					d.mvs.setMB(mbx, mby, m)
				} else {
					d.mvs.set(mbx, mby, i, m)
				}
			}
			if mb.n == 1 {
				mb.mvs[1], mb.mvs[2], mb.mvs[3] = mb.mvs[0], mb.mvs[0], mb.mvs[0]
			}
			info.four, info.mvs = mb.n == 4, mb.mvs
		}
		br.skip(markerLen)
		for i := start; i < end; i++ {
			mb := &mbs[i]
			if mb.skipped {
				continue
			}
			intra := mb.mbType == mbIntra || mb.mbType == mbIntraQ
			if intra {
				mb.acPred = br.bit()
			}
			cbpy, ok := lutCBPY.read(br)
			if !ok {
				return ErrInvalid
			}
			if !intra {
				cbpy = 15 - cbpy
			}
			mb.cbp |= cbpy << 2
			if intraVOP {
				continue
			}
			dcQP := qp
			if mb.mbType == mbIntraQ || mb.mbType == mbInterQ {
				qp = max(1, min(31, qp+dquantDeltas[br.read(2)]))
			}
			if i == start {
				dcQP = qp
			}
			mb.qp = qp
			if intra {
				if mb.useDCVLC = useIntraDCVLC(thr, dcQP); mb.useDCVLC {
					for k := range 6 {
						dc, err := readIntraDC(br, k < 4)
						if err != nil {
							return err
						}
						mb.dc[k] = dc
					}
				}
			}
		}
		for i := start; i < end; i++ {
			mb := &mbs[i]
			mbx, mby := i%f.mbw, i/f.mbw
			switch {
			case mb.skipped && gmc != nil:
				gmc.predictMB(&refs, mbx, mby, p.rounding, &predY, &predC)
				f.putPrediction(mbx, mby, &predY, &predC)
				continue
			case mb.skipped:
				f.predictMB(&refs, mbx, mby, []mv{{}}, p.rounding, v.quarterSample, &predY, &predC)
				f.putPrediction(mbx, mby, &predY, &predC)
				continue
			case mb.mbType == mbIntra || mb.mbType == mbIntraQ:
				c := intraCtx{mode: mode, qp: mb.qp, acPred: mb.acPred, useDCVLC: mb.useDCVLC, quantMPEG: v.quantType, matrix: &intraM, mismatch: true}
				for k := range 6 {
					x, y := blockPosition(mbx, mby, k)
					g := &d.grids[0]
					if k >= 4 {
						g = &d.grids[k-3]
					}
					if err := decodeIntraBlock(br, g, x, y, k < 4, mb.cbp>>(5-k)&1 != 0, &c, &mb.dc[k], &blk); err != nil {
						return err
					}
					idct(&blk)
					f.putIntraBlock(k, mbx, mby, false, &blk)
				}
				continue
			case mb.mcsel:
				gmc.predictMB(&refs, mbx, mby, p.rounding, &predY, &predC)
			default:
				f.predictMB(&refs, mbx, mby, mb.mvs[:mb.n], p.rounding, v.quarterSample, &predY, &predC)
			}
			f.putPrediction(mbx, mby, &predY, &predC)
			for k := range 6 {
				if mb.cbp>>(5-k)&1 == 0 {
					continue
				}
				if err := decodeInterBlock(br, int32(mb.qp), p.altScan, mode, v.quantType, &interM, &blk); err != nil {
					return err
				}
				idct(&blk)
				f.addBlock(k, mbx, mby, false, &blk)
			}
		}
		if br.overrun() {
			return ErrInvalid
		}
		start = end
	}

	return nil
}
