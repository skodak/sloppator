package clip

// The entropy code of the coefficients (H.264, 9.2), with its tables.

// Tables 9-5, by 4 * coefficients + trailing ones, for the contexts 0-1, 2-3, 4-7 and chroma DC.
var (
	tokenLen = [4][68]uint8{
		{1, 0, 0, 0, 6, 2, 0, 0, 8, 6, 3, 0, 9, 8, 7, 5, 10, 9, 8, 6, 11, 10, 9, 7, 13, 11, 10, 8, 13, 13, 11, 9, 13, 13, 13, 10,
			14, 14, 13, 11, 14, 14, 14, 13, 15, 15, 14, 14, 15, 15, 15, 14, 16, 15, 15, 15, 16, 16, 16, 15, 16, 16, 16, 16, 16, 16, 16, 16},
		{2, 0, 0, 0, 6, 2, 0, 0, 6, 5, 3, 0, 7, 6, 6, 4, 8, 6, 6, 4, 8, 7, 7, 5, 9, 8, 8, 6, 11, 9, 9, 6, 11, 11, 11, 7,
			12, 11, 11, 9, 12, 12, 12, 11, 12, 12, 12, 11, 13, 13, 13, 12, 13, 13, 13, 13, 13, 14, 13, 13, 14, 14, 14, 13, 14, 14, 14, 14},
		{4, 0, 0, 0, 6, 4, 0, 0, 6, 5, 4, 0, 6, 5, 5, 4, 7, 5, 5, 4, 7, 5, 5, 4, 7, 6, 6, 4, 7, 6, 6, 4, 8, 7, 7, 5,
			8, 8, 7, 6, 9, 8, 8, 7, 9, 9, 8, 8, 9, 9, 9, 8, 10, 9, 9, 9, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10},
		{2, 0, 0, 0, 6, 1, 0, 0, 6, 6, 3, 0, 6, 7, 7, 6, 6, 8, 8, 7},
	}
	tokenBits = [4][68]uint8{
		{1, 0, 0, 0, 5, 1, 0, 0, 7, 4, 1, 0, 7, 6, 5, 3, 7, 6, 5, 3, 7, 6, 5, 4, 15, 6, 5, 4, 11, 14, 5, 4, 8, 10, 13, 4,
			15, 14, 9, 4, 11, 10, 13, 12, 15, 14, 9, 12, 11, 10, 13, 8, 15, 1, 9, 12, 11, 14, 13, 8, 7, 10, 9, 12, 4, 6, 5, 8},
		{3, 0, 0, 0, 11, 2, 0, 0, 7, 7, 3, 0, 7, 10, 9, 5, 7, 6, 5, 4, 4, 6, 5, 6, 7, 6, 5, 8, 15, 6, 5, 4, 11, 14, 13, 4,
			15, 10, 9, 4, 11, 14, 13, 12, 8, 10, 9, 8, 15, 14, 13, 12, 11, 10, 9, 12, 7, 11, 6, 8, 9, 8, 10, 1, 7, 6, 5, 4},
		{15, 0, 0, 0, 15, 14, 0, 0, 11, 15, 13, 0, 8, 12, 14, 12, 15, 10, 11, 11, 11, 8, 9, 10, 9, 14, 13, 9, 8, 10, 9, 8, 15, 14, 13, 13,
			11, 14, 10, 12, 15, 10, 13, 12, 11, 14, 9, 12, 8, 10, 13, 8, 13, 7, 9, 12, 9, 12, 11, 10, 5, 8, 7, 6, 1, 4, 3, 2},
		{1, 0, 0, 0, 7, 1, 0, 0, 4, 6, 1, 0, 3, 3, 2, 5, 2, 3, 2, 0},
	}
	// Tables 9-7 and 9-8, by coefficients - 1 and zeros before the last; then chroma DC.
	zerosLen = [15][]uint8{
		{1, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 9}, {3, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 6, 6, 6, 6}, {4, 3, 3, 3, 4, 4, 3, 3, 4, 5, 5, 6, 5, 6},
		{5, 3, 4, 4, 3, 3, 3, 4, 3, 4, 5, 5, 5}, {4, 4, 4, 3, 3, 3, 3, 3, 4, 5, 4, 5}, {6, 5, 3, 3, 3, 3, 3, 3, 4, 3, 6}, {6, 5, 3, 3, 3, 2, 3, 4, 3, 6},
		{6, 4, 5, 3, 2, 2, 3, 3, 6}, {6, 6, 4, 2, 2, 3, 2, 5}, {5, 5, 3, 2, 2, 2, 4}, {4, 4, 3, 3, 1, 3}, {4, 4, 2, 1, 3}, {3, 3, 1, 2}, {2, 2, 1}, {1, 1},
	}
	zerosBits = [15][]uint8{
		{1, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 1}, {7, 6, 5, 4, 3, 5, 4, 3, 2, 3, 2, 3, 2, 1, 0}, {5, 7, 6, 5, 4, 3, 4, 3, 2, 3, 2, 1, 1, 0},
		{3, 7, 5, 4, 6, 5, 4, 3, 3, 2, 2, 1, 0}, {5, 4, 3, 7, 6, 5, 4, 3, 2, 1, 1, 0}, {1, 1, 7, 6, 5, 4, 3, 2, 1, 1, 0}, {1, 1, 5, 4, 3, 3, 2, 1, 1, 0},
		{1, 1, 1, 3, 3, 2, 2, 1, 0}, {1, 0, 1, 3, 2, 1, 1, 1}, {1, 0, 1, 3, 2, 1, 1}, {0, 1, 1, 2, 1, 3}, {0, 1, 1, 1, 1}, {0, 1, 1, 1}, {0, 1, 1}, {0, 1},
	}
	zerosLenDC  = [3][]uint8{{1, 2, 3, 3}, {1, 2, 2}, {1, 1}}
	zerosBitsDC = [3][]uint8{{1, 1, 1, 0}, {1, 1, 0}, {1, 0}}
	// Table 9-10, by zeros left - 1 (7 and more are the same) and the run.
	runLen = [7][]uint8{
		{1, 1}, {1, 2, 2}, {2, 2, 2, 2}, {2, 2, 2, 3, 3}, {2, 2, 3, 3, 3, 3}, {2, 3, 3, 3, 3, 3, 3}, {3, 3, 3, 3, 3, 3, 3, 4, 5, 6, 7, 8, 9, 10, 11},
	}
	runBits = [7][]uint8{
		{1, 0}, {1, 1, 0}, {3, 2, 1, 0}, {3, 2, 1, 1, 0}, {3, 2, 3, 2, 1, 0}, {3, 0, 1, 3, 2, 5, 4}, {7, 6, 5, 4, 3, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1},
	}
)

// context is the number of coefficients to expect in a block: as in those left and above.
func (f *frame) context(plane, x, y int) int {
	s := f.mw * 4
	if plane > 0 {
		s = f.mw * 2
	}
	at := y*s + x
	switch n := f.nnz[plane]; {
	case x > 0 && y > 0:
		return (int(n[at-1]) + int(n[at-s]) + 1) >> 1
	case x > 0:
		return int(n[at-1])
	case y > 0:
		return int(n[at-s])
	}
	return 0
}

// residual writes the n levels of lv that are not zero; context -1 is chroma DC.
func (f *frame) residual(lv []int, n, context int) {
	w := f.bw
	var level, run [16]int // from the last one back
	k, zeros, total := 0, 0, 0
	for i := len(lv) - 1; i >= 0; i-- {
		if lv[i] != 0 {
			if k > 0 {
				run[k-1] = zeros
			}
			level[k], zeros = lv[i], 0
			k++
		} else if k > 0 {
			zeros++
			total++
		}
	}
	ones := 0
	for ones < min(n, 3) && (level[ones] == 1 || level[ones] == -1) {
		ones++
	}

	t := 0
	switch {
	case context < 0:
		t = 3
	case context >= 8: // a plain number
		v := (n-1)<<2 | ones
		if n == 0 {
			v = 3
		}
		w.put(uint32(v), 6)
		t = -1
	case context >= 4:
		t = 2
	case context >= 2:
		t = 1
	}
	if t >= 0 {
		w.put(uint32(tokenBits[t][n*4+ones]), uint(tokenLen[t][n*4+ones]))
	}
	if n == 0 {
		return
	}

	for i := range ones {
		w.flag(level[i] < 0)
	}
	size := uint(0) // suffixLength
	if n > 10 && ones < 3 {
		size = 1
	}
	for i := ones; i < n; i++ {
		l := level[i]
		code := 2*l - 2
		if l < 0 {
			code = -2*l - 1
		}
		if i == ones && ones < 3 {
			code -= 2 // it would have been one of the ones
		}
		w.level(code, size)
		if size == 0 {
			size = 1
		}
		if max(l, -l) > 3<<(size-1) && size < 6 {
			size++
		}
	}

	if n < len(lv) {
		if context < 0 {
			w.put(uint32(zerosBitsDC[n-1][total]), uint(zerosLenDC[n-1][total]))
		} else {
			w.put(uint32(zerosBits[n-1][total]), uint(zerosLen[n-1][total]))
		}
	}
	for i := 0; i < n-1 && total > 0; i++ {
		r := min(total, 7) - 1
		w.put(uint32(runBits[r][run[i]]), uint(runLen[r][run[i]]))
		total -= run[i]
	}
}

// level writes one level: a prefix of zeros and a suffix (9.2.2.1).
func (w *bitWriter) level(code int, size uint) {
	switch {
	case size == 0 && code < 14:
		w.put(1, uint(code)+1)
	case size == 0 && code < 30:
		w.put(1, 15)
		w.put(uint32(code-14), 4)
	case size > 0 && code < 15<<size:
		w.put(1, uint(code>>size)+1)
		w.put(uint32(code), size)
	default:
		code -= 15 << size
		if size == 0 {
			code -= 15
		}
		// 15 zeros and 12 bits, then one zero and one bit more for each doubling.
		prefix := uint(15)
		for code >= 1<<(prefix-3) {
			code -= 1 << (prefix - 3)
			prefix++
		}
		w.put(0, prefix)
		w.put(1, 1)
		w.put(uint32(code), prefix-3)
	}
}
