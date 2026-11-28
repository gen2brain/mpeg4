package mpeg4

import "errors"

const (
	codeVOS      = 0xb0
	codeVOSEnd   = 0xb1
	codeUserData = 0xb2
	codeGOV      = 0xb3
	codeVO       = 0xb5
	codeVOP      = 0xb6
)

const (
	spriteNone = iota
	spriteStatic
	spriteGMC
)

const (
	vopI = iota
	vopP
	vopB
	vopS
)

type complexity struct {
	method                                                        int
	opaque, transparent, intraCAE, interCAE, noUpdate, upsampling bool
	intraBlocks, interBlocks, inter4vBlocks, notCodedBlocks       bool
	dctCoefs, dctLines, vlcSymbols, vlcBits                       bool
	apm, npm, interpolateMCQ, forwBackMCQ, halfpel2, halfpel4     bool
	sadct, quarterpel                                             bool
}

func countTrue(flags ...bool) int {
	n := 0
	for _, f := range flags {
		if f {
			n++
		}
	}

	return n
}

func (c *complexity) vopHeaderBits(codingType int) int {
	if c.method > 1 {
		return 0
	}
	shape := 8 * countTrue(c.opaque, c.transparent, c.intraCAE, c.interCAE, c.noUpdate, c.upsampling)
	texture := 8*countTrue(c.intraBlocks, c.notCodedBlocks, c.dctCoefs, c.dctLines, c.vlcSymbols) + 4*countTrue(c.vlcBits)
	inter := 8 * countTrue(c.interBlocks, c.inter4vBlocks, c.apm, c.npm, c.forwBackMCQ, c.halfpel2, c.halfpel4)
	version2 := 8 * countTrue(c.sadct, c.quarterpel)
	switch codingType {
	case vopI:
		return shape + texture + 8*countTrue(c.sadct)
	case vopP:
		return shape + texture + inter + version2
	case vopB:
		return shape + texture + inter + 8*countTrue(c.interpolateMCQ) + version2
	}

	return 0
}

type vol struct {
	objectType     int
	verID          int
	parW, parH     int
	hasControl     bool
	chromaFormat   int
	lowDelay       bool
	timeRes        int
	timeBits       int
	fixedRate      bool
	fixedInc       int
	width, height  int
	interlaced     bool
	obmcDisable    bool
	sprite         int
	warpPoints     int
	warpAccuracy   int
	quantType      bool
	loadIntra      bool
	loadInter      bool
	intraMat       [64]uint8
	interMat       [64]uint8
	quarterSample  bool
	ce             *complexity
	resyncDisable  bool
	partitioned    bool
	rvlc           bool
	reducedRes     bool
	quantPrecision int
	shortHeader    bool
}

type visualObject struct {
	verID int
}

var pixelAspect = [6][2]int{{0, 0}, {1, 1}, {12, 11}, {10, 11}, {16, 11}, {40, 33}}

func timeIncrementBits(res int) int {
	n := 1
	for 1<<n < res {
		n++
	}

	return n
}

func parseVisualObject(data []byte) (visualObject, error) {
	var br bitReader
	br.init(data)
	vo := visualObject{verID: 1}
	if br.bit() {
		vo.verID = int(br.read(4))
		br.skip(3)
	}
	if t := br.read(4); t != 1 {
		return vo, ErrUnsupported
	}
	if br.bit() {
		br.skip(3 + 1)
		if br.bit() {
			br.skip(24)
		}
	}
	if br.overrun() {
		return vo, ErrInvalid
	}

	return vo, nil
}

func parseQuantMatrix(br *bitReader, m *[64]uint8) error {
	last := uint8(0)
	for i := range m {
		v := uint8(br.read(8))
		if v == 0 {
			if i == 0 {
				return ErrInvalid
			}
			for j := i; j < 64; j++ {
				m[j] = last
			}
			return nil
		}
		m[i] = v
		last = v
	}

	return nil
}

func parseComplexity(br *bitReader) (*complexity, error) {
	c := &complexity{method: int(br.read(2))}
	if c.method > 1 {
		return c, nil
	}
	if !br.bit() {
		c.opaque, c.transparent, c.intraCAE, c.interCAE, c.noUpdate, c.upsampling = br.bit(), br.bit(), br.bit(), br.bit(), br.bit(), br.bit()
	}
	if !br.bit() {
		c.intraBlocks, c.interBlocks, c.inter4vBlocks, c.notCodedBlocks = br.bit(), br.bit(), br.bit(), br.bit()
	}
	if !br.marker() {
		return nil, ErrInvalid
	}
	if !br.bit() {
		c.dctCoefs, c.dctLines, c.vlcSymbols, c.vlcBits = br.bit(), br.bit(), br.bit(), br.bit()
	}
	if !br.bit() {
		c.apm, c.npm, c.interpolateMCQ, c.forwBackMCQ, c.halfpel2, c.halfpel4 = br.bit(), br.bit(), br.bit(), br.bit(), br.bit(), br.bit()
	}
	if !br.marker() {
		return nil, ErrInvalid
	}
	if c.method == 1 && !br.bit() {
		c.sadct, c.quarterpel = br.bit(), br.bit()
	}

	return c, nil
}

func parseVOL(data []byte) (*vol, error) {
	var br bitReader
	br.init(data)
	v := &vol{verID: 1, chromaFormat: 1, quantPrecision: 5}
	br.skip(1)
	v.objectType = int(br.read(8))
	if br.bit() {
		v.verID = int(br.read(4))
		br.skip(3)
	}
	switch ar := int(br.read(4)); {
	case ar == 0:
		return nil, ErrInvalid
	case ar < len(pixelAspect):
		v.parW, v.parH = pixelAspect[ar][0], pixelAspect[ar][1]
	case ar == 15:
		v.parW, v.parH = int(br.read(8)), int(br.read(8))
	}
	if br.bit() {
		v.hasControl = true
		v.chromaFormat = int(br.read(2))
		v.lowDelay = br.bit()
		if br.bit() {
			br.skip(15 + 1 + 15 + 1 + 15 + 1 + 3 + 11 + 1 + 15 + 1)
		}
	}
	if v.chromaFormat != 1 {
		return nil, ErrUnsupported
	}
	if shape := br.read(2); shape != 0 {
		return nil, ErrUnsupported
	}
	if !br.marker() {
		return nil, ErrInvalid
	}
	v.timeRes = int(br.read(16))
	if v.timeRes == 0 {
		return nil, ErrInvalid
	}
	v.timeBits = timeIncrementBits(v.timeRes)
	if !br.marker() {
		return nil, ErrInvalid
	}
	if v.fixedRate = br.bit(); v.fixedRate {
		v.fixedInc = int(br.read(v.timeBits))
	}
	if !br.marker() {
		return nil, ErrInvalid
	}
	v.width = int(br.read(13))
	if !br.marker() {
		return nil, ErrInvalid
	}
	v.height = int(br.read(13))
	if !br.marker() {
		return nil, ErrInvalid
	}
	if v.width == 0 || v.height == 0 {
		return nil, ErrInvalid
	}
	v.interlaced = br.bit()
	v.obmcDisable = br.bit()
	if v.verID == 1 {
		v.sprite = int(br.read(1))
	} else {
		v.sprite = int(br.read(2))
	}
	switch v.sprite {
	case spriteNone:
	case spriteGMC:
		v.warpPoints = int(br.read(6))
		v.warpAccuracy = int(br.read(2))
		if v.warpPoints > 3 || br.bit() {
			return nil, ErrUnsupported
		}
	default:
		return nil, ErrUnsupported
	}
	if br.bit() {
		return nil, ErrUnsupported
	}
	if v.quantType = br.bit(); v.quantType {
		if v.loadIntra = br.bit(); v.loadIntra {
			if err := parseQuantMatrix(&br, &v.intraMat); err != nil {
				return nil, err
			}
		}
		if v.loadInter = br.bit(); v.loadInter {
			if err := parseQuantMatrix(&br, &v.interMat); err != nil {
				return nil, err
			}
		}
	}
	if v.verID != 1 {
		v.quarterSample = br.bit()
	}
	if !br.bit() {
		ce, err := parseComplexity(&br)
		if err != nil {
			return nil, err
		}
		v.ce = ce
	}
	v.resyncDisable = br.bit()
	if v.partitioned = br.bit(); v.partitioned {
		v.rvlc = br.bit()
	}
	if v.verID != 1 {
		if br.bit() {
			return nil, ErrUnsupported
		}
		v.reducedRes = br.bit()
	}
	if br.bit() {
		return nil, ErrUnsupported
	}
	if br.overrun() {
		return nil, ErrInvalid
	}

	return v, nil
}

var errTimeMarker = errors.New("mpeg4: time increment marker")

type gov struct {
	hours, minutes, seconds int
	closed, brokenLink      bool
}

func parseGOV(data []byte) (gov, error) {
	var br bitReader
	br.init(data)
	g := gov{hours: int(br.read(5)), minutes: int(br.read(6))}
	if !br.marker() {
		return g, ErrInvalid
	}
	g.seconds = int(br.read(6))
	g.closed, g.brokenLink = br.bit(), br.bit()
	if br.overrun() {
		return g, ErrInvalid
	}

	return g, nil
}

type vop struct {
	codingType    int
	moduloTime    int
	timeInc       int
	coded         bool
	rounding      int
	intraDCThr    int
	topFieldFirst bool
	altScan       bool
	warp          [3][2]int32
	quant         int
	fcodeFwd      int
	fcodeBwd      int
}

func readWarpingMV(br *bitReader) (int32, error) {
	var n int
	switch two := br.read(2); two {
	case 0:
		n = 0
	case 1, 2:
		n = int(two-1)*2 + 1 + int(br.read(1))
	default:
		n = 5
		for br.bit() {
			if n++; n > 14 {
				return 0, ErrInvalid
			}
		}
	}
	var dmv int32
	if n > 0 {
		code := int32(br.read(n))
		if code>>(n-1)&1 == 1 {
			dmv = code
		} else {
			dmv = code - (1<<n - 1)
		}
	}
	if !br.marker() {
		return 0, ErrInvalid
	}

	return dmv, nil
}

func parseVOP(br *bitReader, v *vol) (*vop, error) {
	p := &vop{codingType: int(br.read(2))}
	for br.bit() {
		if p.moduloTime++; br.overrun() {
			return nil, ErrInvalid
		}
	}
	if !br.marker() {
		return nil, ErrInvalid
	}
	p.timeInc = int(br.read(v.timeBits))
	if !br.marker() {
		return nil, errTimeMarker
	}
	if p.coded = br.bit(); !p.coded {
		return p, nil
	}
	if p.codingType == vopP || p.codingType == vopS && v.sprite == spriteGMC {
		p.rounding = int(br.read(1))
	}
	if p.codingType == vopS && v.sprite != spriteGMC {
		return nil, ErrInvalid
	}
	if v.reducedRes && (p.codingType == vopI || p.codingType == vopP) && br.bit() {
		return nil, ErrUnsupported
	}
	if v.ce != nil {
		br.skip(v.ce.vopHeaderBits(p.codingType))
	}
	p.intraDCThr = int(br.read(3))
	if v.interlaced {
		p.topFieldFirst, p.altScan = br.bit(), br.bit()
	}
	if p.codingType == vopS {
		for i := range v.warpPoints {
			for j := range 2 {
				d, err := readWarpingMV(br)
				if err != nil {
					return nil, err
				}
				p.warp[i][j] = d
			}
		}
	}
	if p.quant = int(br.read(v.quantPrecision)); p.quant == 0 {
		return nil, ErrInvalid
	}
	if p.codingType != vopI {
		if p.fcodeFwd = int(br.read(3)); p.fcodeFwd == 0 {
			return nil, ErrInvalid
		}
	}
	if p.codingType == vopB {
		if p.fcodeBwd = int(br.read(3)); p.fcodeBwd == 0 {
			return nil, ErrInvalid
		}
	}
	if br.overrun() {
		return nil, ErrInvalid
	}

	return p, nil
}

var shortFormats = [6][2]int{{}, {128, 96}, {176, 144}, {352, 288}, {704, 576}, {1408, 1152}}

func shortVOL(format int) *vol {
	w, h := shortFormats[format][0], shortFormats[format][1]

	return &vol{
		verID: 1, parW: 12, parH: 11, chromaFormat: 1, lowDelay: true, timeRes: 30000,
		width: w, height: h, obmcDisable: true, resyncDisable: true, quantPrecision: 5, shortHeader: true,
	}
}

func parseShortHeader(br *bitReader) (*vop, int, error) {
	if br.read(22) != 0x20 {
		return nil, 0, ErrInvalid
	}
	p := &vop{timeInc: int(br.read(8)), coded: true, fcodeFwd: 1}
	if !br.marker() || br.bit() {
		return nil, 0, ErrInvalid
	}
	br.skip(3)
	format := int(br.read(3))
	switch format {
	case 0, 6:
		return nil, 0, ErrInvalid
	case 7:
		return nil, 0, ErrUnsupported
	}
	if br.bit() {
		p.codingType = vopP
	}
	if br.read(4) != 0 {
		return nil, 0, ErrUnsupported
	}
	if p.quant = int(br.read(5)); p.quant == 0 {
		return nil, 0, ErrInvalid
	}
	if br.bit() {
		return nil, 0, ErrUnsupported
	}
	for br.bit() {
		if br.skip(8); br.overrun() {
			return nil, 0, ErrInvalid
		}
	}
	if br.overrun() {
		return nil, 0, ErrInvalid
	}

	return p, format, nil
}
