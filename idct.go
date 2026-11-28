package mpeg4

const (
	islowConst = 13
	islowPass1 = 2
)

func descale(x int32, n uint) int32 { return (x + 1<<(n-1)) >> n }

func islow1D(in [8]int32, shift uint) (out [8]int32) {
	z2, z3 := in[2], in[6]
	z1 := (z2 + z3) * 4433
	tmp2 := z1 + z3*-15137
	tmp3 := z1 + z2*6270
	tmp0 := (in[0] + in[4]) << islowConst
	tmp1 := (in[0] - in[4]) << islowConst
	tmp10, tmp13 := tmp0+tmp3, tmp0-tmp3
	tmp11, tmp12 := tmp1+tmp2, tmp1-tmp2

	tmp0, tmp1, tmp2, tmp3 = in[7], in[5], in[3], in[1]
	z1, z2, z3, z4 := tmp0+tmp3, tmp1+tmp2, tmp0+tmp2, tmp1+tmp3
	z5 := (z3 + z4) * 9633
	tmp0 *= 2446
	tmp1 *= 16819
	tmp2 *= 25172
	tmp3 *= 12299
	z1 *= -7373
	z2 *= -20995
	z3 *= -16069
	z4 *= -3196
	z3 += z5
	z4 += z5
	tmp0 += z1 + z3
	tmp1 += z2 + z4
	tmp2 += z2 + z3
	tmp3 += z1 + z4

	out[0] = descale(tmp10+tmp3, shift)
	out[7] = descale(tmp10-tmp3, shift)
	out[1] = descale(tmp11+tmp2, shift)
	out[6] = descale(tmp11-tmp2, shift)
	out[2] = descale(tmp12+tmp1, shift)
	out[5] = descale(tmp12-tmp1, shift)
	out[3] = descale(tmp13+tmp0, shift)
	out[4] = descale(tmp13-tmp0, shift)

	return out
}

func acZero(b *[64]int32) bool {
	var or int32
	for _, v := range b[1:] {
		or |= v
	}

	return or == 0
}

func fillDC(b *[64]int32) {
	v := (b[0] + 4) >> 3
	for i := range b {
		b[i] = v
	}
}

func idctIslow(b *[64]int32) {
	if acZero(b) {
		fillDC(b)
		return
	}
	islowKernel(b)
}

func islowGo(b *[64]int32) {
	for r := range 8 {
		row := (*[8]int32)(b[r*8:])
		if row[1]|row[2]|row[3]|row[4]|row[5]|row[6]|row[7] == 0 {
			dc := row[0] << islowPass1
			for c := range row {
				row[c] = dc
			}
			continue
		}
		*row = islow1D(*row, islowConst-islowPass1)
		for c := range row {
			row[c] = int32(int16(row[c]))
		}
	}
	for c := range 8 {
		var col [8]int32
		for r := range 8 {
			col[r] = b[r*8+c]
		}
		col = islow1D(col, islowConst+islowPass1+3)
		for r := range 8 {
			b[r*8+c] = col[r]
		}
	}
}

var xvidWeights = [4][9]int32{
	{16384, 22725, 21407, 19266, 16384, 12873, 8867, 4520, 0},
	{22725, 31521, 29692, 26722, 22725, 17855, 12299, 6270, 0},
	{21407, 29692, 27969, 25172, 21407, 16819, 11585, 5906, 0},
	{19266, 26722, 25172, 22654, 19266, 15137, 10426, 5315, 0},
}

var (
	xvidWeightSet = [8]int{0, 1, 2, 3, 0, 3, 2, 1}
	xvidRounding  = [8]int32{65536, 3597, 2260, 1203, 0, 120, 512, 512}
	xvidBasis     = makeXvidBasis()
)

func makeXvidBasis() (b [4][8][8]int32) {
	for s, w := range xvidWeights {
		for u := range 8 {
			for k := range 8 {
				phase := (2*k + 1) * u % 32
				switch {
				case u == 0:
					b[s][u][k] = w[0]
				case phase <= 8:
					b[s][u][k] = w[phase]
				case phase <= 16:
					b[s][u][k] = -w[16-phase]
				case phase <= 24:
					b[s][u][k] = -w[phase-16]
				default:
					b[s][u][k] = w[32-phase]
				}
			}
		}
	}

	return b
}

func scaled(c, v int32) int32 { return c * v >> 16 }

func idctXvid(b *[64]int32) { xvidKernel(b) }

func xvidGo(b *[64]int32) {
	var g [64]int32
	for v := range 8 {
		var x [8]int32
		for u := range 8 {
			x[u] = max(-32768, min(32767, b[v*8+u]))
		}
		basis := &xvidBasis[xvidWeightSet[v]]
		rnd := xvidRounding[v]
		out := g[v*8 : v*8+8]
		if x[1]|x[2]|x[3]|x[4]|x[5]|x[6]|x[7] == 0 {
			flat := (basis[0][0]*x[0] + rnd) >> 11
			if flat == 0 {
				out[0] = int32(int16(x[0]))
				continue
			}
			for k := range out {
				out[k] = int32(int16(flat))
			}
			continue
		}
		var acc [8]int32
		for k := range acc {
			acc[k] = rnd
		}
		for u, in := range x {
			if in == 0 {
				continue
			}
			for k := range acc {
				acc[k] += basis[u][k] * in
			}
		}
		for k := range out {
			out[k] = int32(int16(acc[k] >> 11))
		}
	}
	for x := range 8 {
		var c [8]int32
		for r := range 8 {
			c[r] = g[r*8+x]
		}
		p := c[1] + scaled(13036, c[7])
		q := scaled(13036, c[1]) - c[7]
		r := c[3] + scaled(43790, c[5])
		s := scaled(43790, c[3]) - c[5]
		t, d := p-r, q+s
		odd := [4]int32{p + r, scaled(23170, t+d) * 2, scaled(23170, t-d) * 2, q - s}
		g2 := c[2] + scaled(27146, c[6])
		h := scaled(27146, c[2]) - c[6]
		m, n := c[0]+c[4], c[0]-c[4]
		even := [4]int32{m + g2, n + h, n - h, m - g2}
		for k := range 4 {
			b[k*8+x] = int32(int16((even[k] + odd[k]) >> 6))
			b[(7-k)*8+x] = int32(int16((even[k] - odd[k]) >> 6))
		}
	}
}
