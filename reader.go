package mpeg4

import (
	"bytes"
	"io"
	"time"
)

const maxChunk = 1 << 26

// Reader decodes an elementary stream read from an io.Reader.
type Reader struct {
	r     io.Reader
	dec   *Decoder
	buf   []byte
	pos   int
	scan  int
	mode  int
	err   error
	out   []*Picture
	done  bool
	limit int
}

const (
	streamUnknown = iota
	streamMPEG4
	streamShort
)

// NewReader decodes the MPEG-4 Visual or H.263 stream in r, holding about one picture of it in memory.
func NewReader(r io.Reader) *Reader {
	return &Reader{r: r, dec: NewDecoder(""), limit: maxChunk}
}

// Next is the next picture in display order and its time in the stream; io.EOF after the last.
func (r *Reader) Next() (*Picture, time.Duration, error) {
	for len(r.out) == 0 {
		if r.done {
			return nil, 0, io.EOF
		}
		chunk, err := r.chunk()
		if err == io.EOF {
			r.out, r.done = r.dec.Flush(), true
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		pics, err := r.dec.Decode(chunk)
		r.out = append(r.out, pics...)
		if err != nil {
			return nil, 0, err
		}
	}
	p := r.out[0]
	r.out = r.out[1:]

	return p, p.pts, nil
}

func (r *Reader) chunk() ([]byte, error) {
	if r.pos > 0 {
		n := copy(r.buf, r.buf[r.pos:])
		r.buf, r.scan, r.pos = r.buf[:n], r.scan-r.pos, 0
	}
	for {
		if end, ok := r.boundary(); ok {
			r.pos, r.scan = end, end
			return r.buf[:end], nil
		}
		if len(r.buf) > r.limit {
			r.buf, r.scan = r.buf[:0], 0
			return nil, ErrInvalid
		}
		if r.err != nil {
			if len(r.buf) == 0 {
				if r.err == io.EOF {
					return nil, io.EOF
				}
				return nil, r.err
			}
			r.pos, r.scan = len(r.buf), len(r.buf)
			return r.buf, nil
		}
		r.fill()
	}
}

func (r *Reader) fill() {
	if len(r.buf) == cap(r.buf) {
		r.buf = append(r.buf, make([]byte, max(1<<16, len(r.buf)))...)[:len(r.buf)]
	}
	n, err := r.r.Read(r.buf[len(r.buf):cap(r.buf)])
	r.buf = r.buf[:len(r.buf)+n]
	if err != nil {
		r.err = err
	}
}

func (r *Reader) boundary() (int, bool) {
	for {
		i := bytes.Index(r.buf[r.scan:], []byte{0, 0})
		if i < 0 {
			r.scan = max(r.scan, len(r.buf)-1)
			return 0, false
		}
		if i += r.scan; i+3 >= len(r.buf) {
			r.scan = i
			return 0, false
		}
		c := r.buf[i+2]
		switch {
		case (r.mode == streamUnknown || r.mode == streamMPEG4) && c == 1:
			r.mode = streamMPEG4
		case (r.mode == streamUnknown || r.mode == streamShort) && c&0xfc == 0x80:
			r.mode = streamShort
		default:
			r.scan = i + 1
			continue
		}
		if i > 0 {
			return i, true
		}
		r.scan = i + 3
	}
}
