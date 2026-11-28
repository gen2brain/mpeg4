package mpeg4

import (
	"bytes"
	"strconv"
)

type quirks struct {
	divxVersion int
	divxBuild   int
	divxPacked  bool
	xvidBuild   int
	lavcBuild   int
}

func newQuirks() quirks {
	return quirks{divxVersion: -1, divxBuild: -1, xvidBuild: -1, lavcBuild: -1}
}

func parseVOS(data []byte) (int, error) {
	if len(data) < 1 {
		return 0, ErrInvalid
	}
	pl := int(data[0])
	if pl >= 0xe1 && pl <= 0xe8 {
		return pl, ErrUnsupported
	}

	return pl, nil
}

func leadingInt(b []byte) (int, []byte, bool) {
	i := 0
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
	}
	if i == 0 || i > 9 {
		return 0, b, false
	}
	n, _ := strconv.Atoi(string(b[:i]))

	return n, b[i:], true
}

func (q *quirks) userData(b []byte) {
	if i := bytes.Index(b, []byte{0, 0, 1}); i >= 0 {
		b = b[:i]
	}
	if len(b) > 255 {
		b = b[:255]
	}
	if r, ok := bytes.CutPrefix(b, []byte("DivX")); ok {
		if ver, r, ok := leadingInt(r); ok {
			var rest []byte
			switch {
			case bytes.HasPrefix(r, []byte("Build")):
				rest = r[5:]
			case bytes.HasPrefix(r, []byte("b")):
				rest = r[1:]
			}
			if build, r, ok := leadingInt(rest); ok {
				q.divxVersion, q.divxBuild = ver, build
				q.divxPacked = len(r) > 0 && r[0] == 'p'
			}
		}
	}
	if r, ok := bytes.CutPrefix(b, []byte("XviD")); ok {
		if build, _, ok := leadingInt(r); ok {
			q.xvidBuild = build
		}
	}
	if r, ok := bytes.CutPrefix(b, []byte("Lavc")); ok {
		if major, r, ok := leadingInt(r); ok && len(r) > 0 && r[0] == '.' {
			if minor, r, ok := leadingInt(r[1:]); ok && len(r) > 0 && r[0] == '.' {
				if micro, _, ok := leadingInt(r[1:]); ok {
					q.lavcBuild = major<<16 | minor<<8 | micro
				}
			}
		}
	}
	if bytes.HasPrefix(b, []byte("FFmpe")) {
		if i := bytes.Index(b, []byte("build: ")); i >= 0 {
			if build, _, ok := leadingInt(b[i+7:]); ok {
				q.lavcBuild = build
			}
		} else if i := bytes.IndexByte(b, 'b'); i >= 0 {
			if build, _, ok := leadingInt(b[i+1:]); ok {
				q.lavcBuild = build
			}
		}
	}
}

func (q *quirks) fourcc(cc string, v *vol) {
	switch cc {
	case "XVID", "XVIX", "RMP4", "ZMP4", "SIPP":
		if q.xvidBuild < 0 && q.divxVersion < 0 && q.lavcBuild < 0 {
			q.xvidBuild = 0
		}
	case "DIVX":
		if q.xvidBuild < 0 && q.divxVersion < 0 && q.lavcBuild < 0 && v != nil && v.objectType == 0 && !v.hasControl {
			q.divxVersion = 400
		}
	}
	if q.xvidBuild >= 0 {
		q.divxVersion, q.divxBuild = -1, -1
	}
}

func (q *quirks) xvidIDCT() bool { return q.xvidBuild >= 0 }
