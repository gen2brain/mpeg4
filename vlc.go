package mpeg4

type tcoefCode struct {
	code  uint16
	len   uint8
	last  uint8
	run   uint8
	level uint8
}

type vlcCode struct {
	code uint16
	len  uint8
	val  uint8
}

const (
	mbInter = iota
	mbInterQ
	mbInter4V
	mbIntra
	mbIntraQ
	mbStuffing
)

var mcbpcI = []vlcCode{
	{0b1, 1, mbIntra<<2 | 0}, {0b001, 3, mbIntra<<2 | 1}, {0b010, 3, mbIntra<<2 | 2}, {0b011, 3, mbIntra<<2 | 3},
	{0b0001, 4, mbIntraQ<<2 | 0}, {0b000001, 6, mbIntraQ<<2 | 1}, {0b000010, 6, mbIntraQ<<2 | 2}, {0b000011, 6, mbIntraQ<<2 | 3},
	{0b000000001, 9, mbStuffing << 2},
}

var mcbpcP = []vlcCode{
	{0b1, 1, mbInter<<2 | 0}, {0b0011, 4, mbInter<<2 | 1}, {0b0010, 4, mbInter<<2 | 2}, {0b000101, 6, mbInter<<2 | 3},
	{0b011, 3, mbInterQ<<2 | 0}, {0b0000111, 7, mbInterQ<<2 | 1}, {0b0000110, 7, mbInterQ<<2 | 2}, {0b000000101, 9, mbInterQ<<2 | 3},
	{0b010, 3, mbInter4V<<2 | 0}, {0b0000101, 7, mbInter4V<<2 | 1}, {0b0000100, 7, mbInter4V<<2 | 2}, {0b00000101, 8, mbInter4V<<2 | 3},
	{0b00011, 5, mbIntra<<2 | 0}, {0b00000100, 8, mbIntra<<2 | 1}, {0b00000011, 8, mbIntra<<2 | 2}, {0b0000011, 7, mbIntra<<2 | 3},
	{0b000100, 6, mbIntraQ<<2 | 0}, {0b000000100, 9, mbIntraQ<<2 | 1}, {0b000000011, 9, mbIntraQ<<2 | 2}, {0b000000010, 9, mbIntraQ<<2 | 3},
	{0b000000001, 9, mbStuffing << 2},
}

var cbpyCodes = []vlcCode{
	{0b0011, 4, 0}, {0b00101, 5, 1}, {0b00100, 5, 2}, {0b1001, 4, 3},
	{0b00011, 5, 4}, {0b0111, 4, 5}, {0b000010, 6, 6}, {0b1011, 4, 7},
	{0b00010, 5, 8}, {0b000011, 6, 9}, {0b0101, 4, 10}, {0b1010, 4, 11},
	{0b0100, 4, 12}, {0b1000, 4, 13}, {0b0110, 4, 14}, {0b11, 2, 15},
}

var dcSizeLuma = []vlcCode{
	{0b011, 3, 0}, {0b11, 2, 1}, {0b10, 2, 2}, {0b010, 3, 3}, {0b001, 3, 4}, {0b0001, 4, 5},
	{0b00001, 5, 6}, {0b000001, 6, 7}, {0b0000001, 7, 8}, {0b00000001, 8, 9}, {0b000000001, 9, 10},
	{0b0000000001, 10, 11}, {0b00000000001, 11, 12},
}

var dcSizeChroma = []vlcCode{
	{0b11, 2, 0}, {0b10, 2, 1}, {0b01, 2, 2}, {0b001, 3, 3}, {0b0001, 4, 4}, {0b00001, 5, 5},
	{0b000001, 6, 6}, {0b0000001, 7, 7}, {0b00000001, 8, 8}, {0b000000001, 9, 9}, {0b0000000001, 10, 10},
	{0b00000000001, 11, 11}, {0b000000000001, 12, 12},
}

type lut struct {
	bits  int
	entry []uint16
}

func newLUT(bits int, codes []vlcCode) lut {
	l := lut{bits: bits, entry: make([]uint16, 1<<bits)}
	for _, c := range codes {
		free := bits - int(c.len)
		first := int(c.code) << free
		for i := range 1 << free {
			l.entry[first+i] = uint16(c.len)<<8 | uint16(c.val)
		}
	}

	return l
}

func (l *lut) read(br *bitReader) (int, bool) {
	e := l.entry[br.peek(l.bits)]
	if e == 0 {
		return 0, false
	}
	br.skip(int(e >> 8))

	return int(e & 0xff), true
}

const (
	tcoefLUTBits = 12
	rvlcLUTBits  = 15
)

func newTcoefLUT(bits int, codes []tcoefCode) []uint32 {
	t := make([]uint32, 1<<bits)
	for _, c := range codes {
		free := bits - int(c.len)
		first := int(c.code) << free
		for i := range 1 << free {
			t[first+i] = uint32(c.len) | uint32(c.last)<<4 | uint32(c.run)<<5 | uint32(c.level)<<11
		}
	}

	return t
}

var (
	lutMCBPCI    = newLUT(9, mcbpcI)
	lutMCBPCP    = newLUT(9, mcbpcP)
	lutCBPY      = newLUT(6, cbpyCodes)
	lutDCLuma    = newLUT(11, dcSizeLuma)
	lutDCChroma  = newLUT(12, dcSizeChroma)
	lutTcoef     = [2][]uint32{newTcoefLUT(tcoefLUTBits, tcoefIntra[:]), newTcoefLUT(tcoefLUTBits, tcoefInter[:])}
	lutRVLC      = [2][]uint32{newTcoefLUT(rvlcLUTBits, rvlcIntra[:]), newTcoefLUT(rvlcLUTBits, rvlcInter[:])}
	lmaxTable    = [2][2][64]int8{makeLmax(tcoefIntra[:]), makeLmax(tcoefInter[:])}
	rmaxTable    = [2][2][64]int8{makeRmax(tcoefIntra[:]), makeRmax(tcoefInter[:])}
	dquantDeltas = [4]int{-1, -2, 1, 2}
)

func makeLmax(codes []tcoefCode) (t [2][64]int8) {
	for _, c := range codes {
		if int8(c.level) > t[c.last][c.run] {
			t[c.last][c.run] = int8(c.level)
		}
	}

	return t
}

func makeRmax(codes []tcoefCode) (t [2][64]int8) {
	for i := range t {
		for j := range t[i] {
			t[i][j] = -1
		}
	}
	for _, c := range codes {
		if int8(c.run) > t[c.last][c.level] {
			t[c.last][c.level] = int8(c.run)
		}
	}

	return t
}

func readTcoef(br *bitReader, table int) (last bool, run, level int, ok bool) {
	return decodeTcoef(br, table, br.peek(tcoefLUTBits+1))
}

func decodeTcoef(br *bitReader, table int, w uint32) (last bool, run, level int, ok bool) {
	e := lutTcoef[table][w>>1]
	if e == 0 {
		return false, 0, 0, false
	}
	n := int(e & 15)
	br.skip(n + 1)
	level = int(e >> 11)
	if w>>(tcoefLUTBits-n)&1 != 0 {
		level = -level
	}

	return e>>4&1 != 0, int(e >> 5 & 63), level, true
}

func readACEscape(br *bitReader, table int) (last bool, run, level int, err error) {
	br.skip(7)
	switch {
	case !br.bit():
		last, run, level, ok := readTcoef(br, table)
		if !ok {
			return false, 0, 0, ErrInvalid
		}
		lm := int(lmaxTable[table][b2i(last)][run])
		if lm == 0 {
			return false, 0, 0, ErrInvalid
		}
		if level < 0 {
			level -= lm
		} else {
			level += lm
		}
		return last, run, level, nil
	case !br.bit():
		last, run, level, ok := readTcoef(br, table)
		if !ok {
			return false, 0, 0, ErrInvalid
		}
		a := level
		if a < 0 {
			a = -a
		}
		rm := int8(-1)
		if a < 64 {
			rm = rmaxTable[table][b2i(last)][a]
		}
		if rm < 0 {
			return false, 0, 0, ErrInvalid
		}
		return last, run + int(rm) + 1, level, nil
	}
	last = br.bit()
	run = int(br.read(6))
	if !br.marker() {
		return false, 0, 0, ErrInvalid
	}
	level = int(int32(br.read(12)<<20) >> 20)
	if !br.marker() || level == 0 || level == -2048 {
		return false, 0, 0, ErrInvalid
	}

	return last, run, level, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}

	return 0
}

func readShortACEvent(br *bitReader) (last bool, run, level int, err error) {
	if br.peek(7) != 0b0000011 {
		last, run, level, ok := readTcoef(br, 1)
		if !ok {
			return false, 0, 0, ErrInvalid
		}
		return last, run, level, nil
	}
	br.skip(7)
	last = br.bit()
	run = int(br.read(6))
	level = int(int8(br.read(8)))
	if level == 0 || level == -128 {
		return false, 0, 0, ErrInvalid
	}

	return last, run, level, nil
}

const (
	coefMPEG4 = iota
	coefShort
	coefRVLC
)

func readCoefEvent(br *bitReader, mode, table int) (last bool, run, level int, err error) {
	switch mode {
	case coefShort:
		return readShortACEvent(br)
	case coefRVLC:
		return readRVLCEvent(br, table)
	}
	if w := br.peek(tcoefLUTBits + 1); w>>(tcoefLUTBits-6) != 0b0000011 {
		last, run, level, ok := decodeTcoef(br, table, w)
		if !ok {
			return false, 0, 0, ErrInvalid
		}
		return last, run, level, nil
	}

	return readACEscape(br, table)
}

func readRVLCEvent(br *bitReader, table int) (last bool, run, level int, err error) {
	if br.peek(5) != 0b00001 {
		e := lutRVLC[table][br.peek(rvlcLUTBits)]
		if e == 0 {
			return false, 0, 0, ErrInvalid
		}
		br.skip(int(e & 15))
		level = int(e >> 11)
		if br.bit() {
			level = -level
		}
		return e>>4&1 != 0, int(e >> 5 & 63), level, nil
	}
	br.skip(5)
	last = br.bit()
	run = int(br.read(6))
	if !br.marker() {
		return false, 0, 0, ErrInvalid
	}
	level = int(br.read(11))
	if !br.marker() || br.read(4) != 0 || level == 0 {
		return false, 0, 0, ErrInvalid
	}
	if br.bit() {
		level = -level
	}

	return last, run, level, nil
}
