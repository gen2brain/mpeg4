package mpeg4

import (
	"container/heap"
	"io"
	"strings"
	"time"
)

// Samples is a track of MPEG-4 Visual samples, as a container indexes it.
type Samples interface {
	Len() int
	SampleTime(i int) (pts time.Duration, key bool)
	SampleData(i int, buf []byte) (data, config []byte, err error)
}

// Video decodes a track of samples into pictures in display order.
type Video struct {
	// Decoder decodes the samples.
	Decoder *Decoder

	src     Samples
	next    int
	buf     []byte
	config  bool
	times   timeHeap
	last    [2]time.Duration
	shown   int
	out     []*Picture
	done    bool
	err     error
	seeking bool
	from    time.Duration
}

var msmpeg4 = map[string]bool{
	"DIV3": true, "MP43": true, "MPG3": true, "DIV4": true, "DIV5": true, "DIV6": true, "DVX3": true,
	"AP41": true, "COL1": true, "COL0": true, "MP42": true, "DIV2": true, "MPG4": true, "MP41": true,
	"3IVD": true, "3IV1": true,
}

// NewVideo prepares s for decoding; fourcc is the container's codec tag, or empty.
func NewVideo(s Samples, fourcc string) (*Video, error) {
	if msmpeg4[strings.ToUpper(fourcc)] {
		return nil, ErrUnsupported
	}

	return &Video{Decoder: NewDecoder(fourcc), src: s}, nil
}

// Seek makes Next continue with the first picture at or after t.
func (v *Video) Seek(t time.Duration) error {
	key, first := -1, -1
	for i := range v.src.Len() {
		at, isKey := v.src.SampleTime(i)
		if !isKey {
			continue
		}
		if first < 0 {
			first = i
		}
		if at <= t {
			key = i
		}
	}
	if key < 0 {
		key = max(first, 0)
	}
	v.Decoder.reset()
	v.next, v.out, v.times, v.shown = key, v.out[:0], v.times[:0], 0
	v.done, v.err, v.from, v.seeking = false, nil, t, true

	return nil
}

// Next is the next picture and its presentation time; io.EOF after the last.
func (v *Video) Next() (*Picture, time.Duration, error) {
	for {
		p, at, err := v.take()
		if err != nil || !v.seeking || at >= v.from {
			v.seeking = false
			return p, at, err
		}
	}
}

func (v *Video) take() (*Picture, time.Duration, error) {
	for len(v.out) == 0 {
		switch {
		case v.err != nil:
			return nil, 0, v.err
		case v.done:
			return nil, 0, io.EOF
		case v.next >= v.src.Len():
			v.out, v.done = append(v.out, v.Decoder.Flush()...), true
		default:
			v.err = v.feed(v.next)
			v.next++
		}
	}
	p := v.out[0]
	v.out = v.out[1:]
	var at time.Duration
	if len(v.times) > 0 {
		at = heap.Pop(&v.times).(time.Duration)
	} else if v.shown > 1 {
		at = 2*v.last[1] - v.last[0]
	} else if v.shown == 1 {
		at = v.last[1]
	}
	v.last = [2]time.Duration{v.last[1], at}
	v.shown++

	return p, at, nil
}

func (v *Video) feed(i int) error {
	data, config, err := v.src.SampleData(i, v.buf)
	if err != nil {
		return err
	}
	v.buf = data
	if !v.config {
		v.config = true
		if len(config) > 0 {
			pics, err := v.Decoder.Decode(config)
			v.out = append(v.out, pics...)
			if err != nil {
				return err
			}
		}
	}
	if len(data) == 0 {
		return nil
	}
	at, _ := v.src.SampleTime(i)
	d := v.Decoder
	coded, notCoded, dropped := d.coded, d.notCoded, d.dropped
	pics, err := d.Decode(data)
	v.out = append(v.out, pics...)
	if d.coded > coded || d.notCoded > notCoded && d.hs.quirks.divxPacked {
		heap.Push(&v.times, at)
	}
	for range d.dropped - dropped {
		if len(v.times) > 0 {
			heap.Pop(&v.times)
		}
	}

	return err
}

type timeHeap []time.Duration

func (h timeHeap) Len() int           { return len(h) }
func (h timeHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h timeHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *timeHeap) Push(x any)        { *h = append(*h, x.(time.Duration)) }
func (h *timeHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]

	return x
}
