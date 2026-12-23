package clip

// Intra prediction (H.264, 8.3): from the pixels left of a block and above it.

// likely is the prediction a decoder expects for the 4x4 block at x, y.
func (f *frame) likely(x, y int) int {
	if x == 0 || y == 0 {
		return 2
	}
	at := y*f.mw*4 + x
	return int(min(f.modes[at-1], f.modes[at-f.mw*4]))
}

// predict4 fills in the predictions of block i of a macroblock, at x, y in blocks of the
// picture, and tells which can be used, a bit for each.
func (f *frame) predict4(x, y, i int, out *[9][16]byte) (ok int) {
	r, s := f.rec[0].p, f.rec[0].stride
	at := y*4*s + x*4
	left, top := x > 0, y > 0
	// e has the pixels around: left from the bottom up, the corner, above, above right.
	var e [13]int
	const c = 4 // the corner
	if left {
		for j := range 4 {
			e[c-1-j] = int(r[at+j*s-1])
		}
	}
	if top {
		up := r[at-s:]
		for j := range 4 {
			e[c+1+j] = int(up[j])
		}
		more := false // is there something above right yet?
		switch bx, by := x&3, y&3; {
		case by == 0:
			more = x+1 < f.mw*4
		case bx < 3:
			more = i != 3 && i != 7 && i != 11 && i != 13 && i != 15 && i != 5
		}
		for j := range 4 {
			if more {
				e[c+5+j] = int(up[4+j])
			} else {
				e[c+5+j] = int(up[3])
			}
		}
	}
	if left && top {
		e[c] = int(r[at-s-1])
	}
	avg2 := func(i int) byte { return byte((e[i] + e[i+1] + 1) >> 1) }
	avg3 := func(i int) byte { return byte((e[i-1] + 2*e[i] + e[i+1] + 2) >> 2) }

	dc := 128
	switch {
	case left && top:
		dc = (e[0] + e[1] + e[2] + e[3] + e[5] + e[6] + e[7] + e[8] + 4) >> 3
	case left:
		dc = (e[0] + e[1] + e[2] + e[3] + 2) >> 2
	case top:
		dc = (e[5] + e[6] + e[7] + e[8] + 2) >> 2
	}
	for k := range 16 {
		px, py := k&3, k>>2
		out[2][k] = byte(dc)
		if top {
			out[0][k] = byte(e[c+1+px])
			if px+py == 6 { // diagonal down left
				out[3][k] = byte((e[c+7] + 3*e[c+8] + 2) >> 2)
			} else {
				out[3][k] = avg3(c + 2 + px + py)
			}
			if py&1 == 0 { // vertical left
				out[7][k] = avg2(c + 1 + px + py>>1)
			} else {
				out[7][k] = avg3(c + 2 + px + py>>1)
			}
		}
		if left {
			out[1][k] = byte(e[c-1-py])
			switch z := px + 2*py; { // horizontal up
			case z > 5:
				out[8][k] = byte(e[0])
			case z == 5:
				out[8][k] = byte((e[1] + 3*e[0] + 2) >> 2)
			case z&1 == 0:
				out[8][k] = avg2(c - 2 - (py + px>>1))
			default:
				out[8][k] = avg3(c - 2 - (py + px>>1))
			}
		}
		if left && top {
			out[4][k] = avg3(c + px - py) // diagonal down right
			switch z := 2*px - py; {      // vertical right
			case z >= 0 && z&1 == 0:
				out[5][k] = avg2(c + px - py>>1)
			case z >= 0:
				out[5][k] = avg3(c + px - py>>1)
			case z == -1:
				out[5][k] = avg3(c)
			default:
				out[5][k] = avg3(c + 1 - py)
			}
			switch z := 2*py - px; { // horizontal down
			case z >= 0 && z&1 == 0:
				out[6][k] = avg2(c - 1 - (py - px>>1))
			case z >= 0:
				out[6][k] = avg3(c - (py - px>>1))
			case z == -1:
				out[6][k] = avg3(c)
			default:
				out[6][k] = avg3(c - 1 + px)
			}
		}
	}
	ok = 1 << 2
	if top {
		ok |= 1<<0 | 1<<3 | 1<<7
	}
	if left {
		ok |= 1<<1 | 1<<8
	}
	if left && top {
		ok |= 1<<4 | 1<<5 | 1<<6
	}
	return ok
}

// predict makes prediction m (vertical, horizontal, DC, plane) of a luma macroblock.
func predict(rec plane, mx, my, n, m int, out []byte) bool {
	r, s := rec.p, rec.stride
	at := my*n*s + mx*n
	left, top := mx > 0, my > 0
	switch m {
	case 0:
		if !top {
			return false
		}
		for y := range n {
			copy(out[y*n:y*n+n], r[at-s:])
		}
	case 1:
		if !left {
			return false
		}
		for y := range n {
			fill(out[y*n:y*n+n], r[at+y*s-1])
		}
	case 2:
		sum, k := 0, 0
		if top {
			for x := range n {
				sum += int(r[at-s+x])
			}
			k += n
		}
		if left {
			for y := range n {
				sum += int(r[at+y*s-1])
			}
			k += n
		}
		v := byte(128)
		if k > 0 {
			v = byte((sum + k/2) / k)
		}
		fill(out[:n*n], v)
	case 3:
		if !left || !top {
			return false
		}
		slope(r, s, at, n, out)
	}
	return true
}

func fill(b []byte, v byte) {
	for i := range b {
		b[i] = v
	}
}

// slope is the plane prediction: an even change in both directions.
func slope(r []byte, s, at, n int, out []byte) {
	half := n / 2
	h, v := 0, 0
	for i := 1; i <= half; i++ {
		h += i * (int(r[at-s+half-1+i]) - int(r[at-s+half-1-i]))
		v += i * (int(r[at+(half-1+i)*s-1]) - int(r[at+(half-1-i)*s-1]))
	}
	var b, c int
	if n == 16 {
		b, c = (5*h+32)>>6, (5*v+32)>>6
	} else {
		b, c = (34*h+32)>>6, (34*v+32)>>6
	}
	a := 16 * (int(r[at+(n-1)*s-1]) + int(r[at-s+n-1]))
	for y := range n {
		for x := range n {
			out[y*n+x] = clip8((a + b*(x-half+1) + c*(y-half+1) + 16) >> 5)
		}
	}
}

// predictChroma has the predictions in the order of chroma: DC, horizontal, vertical, plane.
func predictChroma(rec plane, mx, my, m int, out []byte) bool {
	if m > 0 {
		return predict(rec, mx, my, 8, []int{0, 1, 0, 3}[m], out)
	}
	r, s := rec.p, rec.stride
	at := my*8*s + mx*8
	left, top := mx > 0, my > 0
	for b := range 4 { // each quarter has a DC of its own
		x, y := b&1*4, b>>1*4
		up, side := 0, 0
		for i := range 4 {
			if top {
				up += int(r[at-s+x+i])
			}
			if left {
				side += int(r[at+(y+i)*s-1])
			}
		}
		v := 128
		switch {
		case top && left && b != 1 && b != 2:
			v = (up + side + 4) >> 3
		case top && (b == 1 || !left):
			v = (up + 2) >> 2
		case left && (b == 2 || !top):
			v = (side + 2) >> 2
		case top:
			v = (up + 2) >> 2
		case left:
			v = (side + 2) >> 2
		}
		for j := range 4 {
			fill(out[(y+j)*8+x:(y+j)*8+x+4], byte(v))
		}
	}
	return true
}
