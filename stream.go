package mpeg4

type headerState struct {
	profile int
	voVerID int
	vol     *vol
	quirks  quirks
	fourcc  string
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
		s.vol = v
		s.quirks.fourcc(s.fourcc, v)
	case u.code == codeGOV:
		_, err := parseGOV(u.data)
		return nil, nil, err
	case u.code == codeVOP:
		if s.vol == nil {
			return nil, nil, ErrInvalid
		}
		br := &bitReader{}
		br.init(u.data)
		p, err := parseVOP(br, s.vol)

		return p, br, err
	}

	return nil, nil, nil
}
