package mpeg4

type warp struct {
	points         int
	s              int64
	w, h           int64
	p0             [2]int64
	v1, v2         [2]int64
	r              int64
	wPrime, hPrime int64
}

func divRoundDown(n, d int64) int64 {
	if n >= 0 {
		return (n + d/2) / d
	}

	return -((-n + (d-1)/2) / d)
}

func divRoundAway(n, d int64) int64 {
	if n >= 0 {
		return (n + d/2) / d
	}

	return -((-n + d/2) / d)
}

func pow2AtLeast(n int64) int64 {
	v := int64(1)
	for v < n {
		v <<= 1
	}

	return v
}

func newWarp(v *vol, p *vop) *warp {
	g := &warp{points: v.warpPoints, s: 2 << v.warpAccuracy, w: int64(v.width), h: int64(v.height)}
	half := g.s / 2
	du := func(k int) int64 { return int64(p.warp[k][0]) }
	dv := func(k int) int64 { return int64(p.warp[k][1]) }
	var p1, p2 [2]int64
	if g.points >= 1 {
		g.p0 = [2]int64{half * du(0), half * dv(0)}
	}
	if g.points >= 2 {
		p1 = [2]int64{half * (2*g.w + du(1) + du(0)), half * (dv(1) + dv(0))}
	}
	if g.points >= 3 {
		p2 = [2]int64{half * (du(2) + du(0)), half * (2*g.h + dv(2) + dv(0))}
	}
	g.r = 16 / g.s
	g.wPrime, g.hPrime = pow2AtLeast(g.w), pow2AtLeast(g.h)
	r, w, h, wp, hp := g.r, g.w, g.h, g.wPrime, g.hPrime
	if g.points >= 2 {
		g.v1 = [2]int64{
			16*wp + divRoundAway((w-wp)*(r*g.p0[0])+wp*(r*p1[0]-16*w), w),
			divRoundAway((w-wp)*(r*g.p0[1])+wp*(r*p1[1]), w),
		}
	}
	if g.points >= 3 {
		g.v2 = [2]int64{
			divRoundAway((h-hp)*(r*g.p0[0])+hp*(r*p2[0]), h),
			16*hp + divRoundAway((h-hp)*(r*g.p0[1])+hp*(r*p2[1]-16*h), h),
		}
	}

	return g
}

func (g *warp) luma(i, j int64) (int64, int64) {
	switch g.points {
	case 0:
		return g.s * i, g.s * j
	case 1:
		return g.p0[0] + g.s*i, g.p0[1] + g.s*j
	case 2:
		den := g.wPrime * g.r
		a := -g.r*g.p0[0] + g.v1[0]
		b := g.r*g.p0[1] - g.v1[1]
		c := -g.r*g.p0[1] + g.v1[1]
		return g.p0[0] + divRoundDown(a*i+b*j, den), g.p0[1] + divRoundDown(c*i+a*j, den)
	}
	den := g.wPrime * g.hPrime * g.r
	f := g.p0[0] + divRoundDown((-g.r*g.p0[0]+g.v1[0])*g.hPrime*i+(-g.r*g.p0[0]+g.v2[0])*g.wPrime*j, den)
	gg := g.p0[1] + divRoundDown((-g.r*g.p0[1]+g.v1[1])*g.hPrime*i+(-g.r*g.p0[1]+g.v2[1])*g.wPrime*j, den)

	return f, gg
}

func (g *warp) chroma(ic, jc int64) (int64, int64) {
	ci, cj := 4*ic+1, 4*jc+1
	switch g.points {
	case 0:
		return g.s * ic, g.s * jc
	case 1:
		return g.p0[0]>>1 | g.p0[0]&1 + g.s*ic, g.p0[1]>>1 | g.p0[1]&1 + g.s*jc
	case 2:
		den := 4 * g.wPrime * g.r
		a := -g.r*g.p0[0] + g.v1[0]
		b := g.r*g.p0[1] - g.v1[1]
		c := -g.r*g.p0[1] + g.v1[1]
		return divRoundDown(a*ci+b*cj+2*g.wPrime*g.r*g.p0[0]-16*g.wPrime, den),
			divRoundDown(c*ci+a*cj+2*g.wPrime*g.r*g.p0[1]-16*g.wPrime, den)
	}
	den := 4 * g.wPrime * g.hPrime * g.r
	whr := 2 * g.wPrime * g.hPrime * g.r
	f := divRoundDown((-g.r*g.p0[0]+g.v1[0])*g.hPrime*ci+(-g.r*g.p0[0]+g.v2[0])*g.wPrime*cj+whr*g.p0[0]-16*g.wPrime*g.hPrime, den)
	gg := divRoundDown((-g.r*g.p0[1]+g.v1[1])*g.hPrime*ci+(-g.r*g.p0[1]+g.v2[1])*g.wPrime*cj+whr*g.p0[1]-16*g.wPrime*g.hPrime, den)

	return f, gg
}

func floorDiv(n, d int64) int64 {
	q := n / d
	if n%d < 0 {
		q--
	}

	return q
}

func (g *warp) sample(ref *plane, f, gg int64, rc int64) uint8 {
	s := g.s
	fx, fy := floorDiv(f, s), floorDiv(gg, s)
	ri, rj := f-fx*s, gg-fy*s
	x, y := int(fx), int(fy)
	y00, y01 := int64(ref.fetch(x, y)), int64(ref.fetch(x+1, y))
	y10, y11 := int64(ref.fetch(x, y+1)), int64(ref.fetch(x+1, y+1))
	v := ((s-rj)*((s-ri)*y00+ri*y01) + rj*((s-ri)*y10+ri*y11) + s*s/2 - rc) / (s * s)

	return uint8(max(0, min(255, v)))
}

func (g *warp) predictMB(refs *[3]plane, mbx, mby, rnd int, y *[256]uint8, c *[2][64]uint8) {
	rc := int64(rnd)
	for j := range 16 {
		for i := range 16 {
			f, gg := g.luma(int64(mbx*16+i), int64(mby*16+j))
			y[j*16+i] = g.sample(&refs[0], f, gg, rc)
		}
	}
	for j := range 8 {
		for i := range 8 {
			f, gg := g.chroma(int64(mbx*8+i), int64(mby*8+j))
			c[0][j*8+i] = g.sample(&refs[1], f, gg, rc)
			c[1][j*8+i] = g.sample(&refs[2], f, gg, rc)
		}
	}
}

func (g *warp) averageMV(mbx, mby int, qpel bool, fcode int) mv {
	var sx, sy int64
	for j := range int64(16) {
		for i := range int64(16) {
			x, y := int64(mbx*16)+i, int64(mby*16)+j
			f, gg := g.luma(x, y)
			sx += f - g.s*x
			sy += gg - g.s*y
		}
	}
	unit := int64(2)
	if qpel {
		unit = 4
	}
	lim := int64(32) << (fcode - 1)
	ax := max(-lim, min(lim-1, divRoundAway(unit*sx, 256*g.s)))
	ay := max(-lim, min(lim-1, divRoundAway(unit*sy, 256*g.s)))

	return mv{int32(ax), int32(ay)}
}
