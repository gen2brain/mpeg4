package mpeg4

type headerState struct {
	profile int
	voVerID int
	vol     *vol
	quirks  quirks
	fourcc  string

	govTime    int64
	govPending bool
}

func newHeaderState(fourcc string) *headerState {
	return &headerState{voVerID: 1, quirks: newQuirks(), fourcc: fourcc}
}

func (s *headerState) unit(u unit) (*vop, *bitReader, error) {
	switch {
	case u.code == codeVOS:
		pl, err := parseVOS(u.data)
		s.profile = pl
		return nil, nil, err
	case u.code == codeVO:
		vo, err := parseVisualObject(u.data)
		s.voVerID = vo.verID
		return nil, nil, err
	case u.code == codeUserData:
		s.quirks.userData(u.data)
		s.quirks.fourcc(s.fourcc, s.vol)
	case u.code >= 0x20 && u.code <= 0x2f:
		v, err := parseVOL(u.data)
		if err != nil {
			return nil, nil, err
		}
		if s.vol != nil && s.vol.timeRes == v.timeRes {
			v.timeBits = s.vol.timeBits
		}
		s.vol = v
		s.quirks.fourcc(s.fourcc, v)
	case u.code == codeGOV:
		g, err := parseGOV(u.data)
		if err == nil {
			s.govTime, s.govPending = int64(g.hours*3600+g.minutes*60+g.seconds), true
		}
		return nil, nil, err
	case u.code == codeVOP:
		if s.vol == nil {
			return nil, nil, ErrInvalid
		}
		br := &bitReader{}
		br.init(u.data)
		p, err := parseVOP(br, s.vol)
		if err == errTimeMarker {
			p, err = s.guessTimeBits(br, u.data)
		}

		return p, br, err
	}

	return nil, nil, nil
}

func (s *headerState) guessTimeBits(br *bitReader, data []byte) (*vop, error) {
	for n := 1; n <= 16; n++ {
		v := *s.vol
		v.timeBits = n
		br.init(data)
		if p, err := parseVOP(br, &v); err == nil && p.coded {
			s.vol.timeBits = n
			return p, nil
		}
	}

	return nil, ErrInvalid
}
