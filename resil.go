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
