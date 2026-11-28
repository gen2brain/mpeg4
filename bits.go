package mpeg4

import "encoding/binary"

type bitReader struct {
	data []byte
	pos  int
}

func (b *bitReader) init(data []byte) { *b = bitReader{data: data} }

func (b *bitReader) bitsLeft() int { return len(b.data)*8 - b.pos }

func (b *bitReader) overrun() bool { return b.pos > len(b.data)*8 }

func (b *bitReader) peek(n int) uint32 {
	p := b.pos >> 3
	var v uint64
	if p >= 0 && p+8 <= len(b.data) {
		v = binary.BigEndian.Uint64(b.data[p:])
	} else {
		for i := range 8 {
			v <<= 8
			if p+i >= 0 && p+i < len(b.data) {
				v |= uint64(b.data[p+i])
			}
		}
	}

	return uint32(v << uint(b.pos&7) >> uint(64-n))
}

func (b *bitReader) read(n int) uint32 {
	if n == 0 {
		return 0
	}
	v := b.peek(n)
	b.pos += n

	return v
}

func (b *bitReader) bit() bool { return b.read(1) != 0 }

func (b *bitReader) skip(n int) { b.pos += n }

func (b *bitReader) align() { b.pos = (b.pos + 7) &^ 7 }

func (b *bitReader) marker() bool { return b.read(1) == 1 }

type unit struct {
	code uint8
	data []byte
}

func splitUnits(b []byte) []unit {
	var units []unit
	start := -1
	for i := 0; i+3 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 {
			continue
		}
		if start >= 0 {
			units = append(units, unit{b[start+3], b[min(start+4, i):i]})
		}
		start = i
		i += 2
	}
	if start >= 0 && start+3 < len(b) {
		units = append(units, unit{b[start+3], b[start+4:]})
	}

	return units
}

func isShortHeader(b []byte) bool {
	return len(b) >= 3 && b[0] == 0 && b[1] == 0 && b[2]&0xfc == 0x80
}

func splitPictures(b []byte) [][]byte {
	var pics [][]byte
	start := -1
	for i := 0; i+2 < len(b); i++ {
		if !isShortHeader(b[i:]) {
			continue
		}
		if start >= 0 {
			pics = append(pics, b[start:i])
		}
		start = i
		i += 2
	}
	if start >= 0 {
		pics = append(pics, b[start:])
	}

	return pics
}
