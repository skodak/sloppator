package clip

import (
	"encoding/binary"
	"errors"
	"image"
)

// Our own pictures, read back: only what this encoder writes, which is the smaller part of H.264.

var errPicture = errors.New("a picture of this video cannot be read")

// Picture decodes frame n, from 1.
func (c *Clip) Picture(n int) (*image.RGBA, error) {
	e, err := NewH264(c.W, c.H, c.FPS, DefaultQP)
	if err != nil {
		return nil, err
	}
	if n < 1 || n > len(c.Frames) {
		return nil, errPicture
	}
	f, err := e.decode(c.Frames[n-1])
	if err != nil {
		return nil, err
	}
	return f.rgb(), nil
}

// newFrame has room for a picture.
func (e *H264) newFrame() *frame {
	f := &frame{H264: e, qpc: chromaQP(e.qp)}
	for i := range 3 {
		s, h := e.mw*16, e.mh*16
		if i > 0 {
			s, h = s/2, h/2
		}
		f.rec[i] = plane{make([]byte, s*h), s}
		f.nnz[i] = make([]uint8, s*h/16)
	}
	f.modes = make([]int8, e.mw*e.mh*16)
	return f
}

// decode reads one NAL unit of Frame.
func (e *H264) decode(nal []byte) (*frame, error) {
	if len(nal) < 2 || nal[0] != 0x65 {
		return nil, errPicture
	}
	f := e.newFrame()
	r := &bitReader{b: unescape(nal[1:])}
	r.skip(idrAt)
	r.ue()    // idr_pic_id
	r.skip(3) // no_output_of_prior_pics, long_term_reference, slice_qp_delta 0
	for my := range e.mh {
		for mx := range e.mw {
			if !f.readMacroblock(r, mx, my) || r.over {
				return nil, errPicture
			}
		}
	}
	f.deblock()
	return f, nil
}

func (f *frame) readMacroblock(r *bitReader, mx, my int) bool {
	S, bs := f.rec[0].stride, f.mw*4
	at := my*16*S + mx*16
	kind := int(r.ue())
	if kind > 24 { // 0 is in 4x4 blocks, 1 to 24 as one; others we never write
		return false
	}
	cbp := 0
	var modes [16]int8
	if kind == 0 {
		for i := range 16 {
			x, y := mx*4+blockX[i], my*4+blockY[i]
			m := f.likely(x, y)
			if r.get(1) == 0 {
				other := int(r.get(3))
				if other >= m {
					other++
				}
				m = other
			}
			modes[i] = int8(m)
			f.modes[y*bs+x] = modes[i]
		}
	}
	chromaMode := int(r.ue())
	if chromaMode > 3 {
		return false
	}
	if kind == 0 {
		code := r.ue()
		if code > 47 {
			return false
		}
		cbp = intraCBP[code]
		if cbp > 0 && r.ue() != 0 { // the quantizer is the same everywhere
			return false
		}
		for i := range 16 {
			x, y := mx*4+blockX[i], my*4+blockY[i]
			var b block
			n := 0
			if cbp>>uint(i/4)&1 != 0 {
				var ok bool
				if n, ok = r.residual(b[:], f.context(0, x, y)); !ok {
					return false
				}
			}
			f.nnz[0][y*bs+x] = uint8(n)
			var preds [9][16]byte
			if f.predict4(x, y, i, &preds)>>uint(modes[i])&1 == 0 {
				return false
			}
			b.dequant(f.qp, 0)
			b.inverse()
			b.add(f.rec[0].p[y*4*S+x*4:], S, preds[modes[i]][:], 4)
		}
	} else {
		if r.ue() != 0 {
			return false
		}
		cbp = (kind - 1) / 4 % 3 << 4
		var pred [256]byte
		if !predict(f.rec[0], mx, my, 16, (kind-1)%4, pred[:]) {
			return false
		}
		var levels, dc block
		if _, ok := r.residual(levels[:], f.context(0, mx*4, my*4)); !ok {
			return false
		}
		for i, z := range zigzag {
			dc[z] = levels[i]
		}
		f.dequantDC(&dc)
		for i := range 16 {
			x, y := mx*4+blockX[i], my*4+blockY[i]
			var b block
			n := 0
			if kind > 12 {
				var ok bool
				if n, ok = r.residual(b[1:], f.context(0, x, y)); !ok {
					return false
				}
			}
			f.nnz[0][y*bs+x] = uint8(n)
			f.modes[y*bs+x] = 2
			b.dequant(f.qp, 1)
			b[0] = dc[blockY[i]*4+blockX[i]]
			b.inverse()
			b.add(f.rec[0].p[at+blockY[i]*4*S+blockX[i]*4:], S, pred[blockY[i]*64+blockX[i]*4:], 16)
		}
	}
	return f.readChroma(r, mx, my, chromaMode, cbp>>4)
}

func (f *frame) readChroma(r *bitReader, mx, my, mode, cbp int) bool {
	S := f.rec[1].stride
	at := my*8*S + mx*8
	var dc [2][4]int
	if cbp > 0 {
		for i := range 2 {
			if _, ok := r.residual(dc[i][:], -1); !ok {
				return false
			}
		}
	}
	for i := range 2 {
		var pred [64]byte
		if !predictChroma(f.rec[1+i], mx, my, mode, pred[:]) {
			return false
		}
		f.dequantChromaDC(&dc[i])
		for k := range 4 {
			x, y := mx*2+k&1, my*2+k>>1
			var b block
			n := 0
			if cbp == 2 {
				var ok bool
				if n, ok = r.residual(b[1:], f.context(1+i, x, y)); !ok {
					return false
				}
			}
			f.nnz[1+i][y*f.mw*2+x] = uint8(n)
			b.dequant(f.qpc, 1)
			b[0] = dc[i][k]
			b.inverse()
			px, py := k&1*4, k>>1*4
			b.add(f.rec[1+i].p[at+py*S+px:], S, pred[py*8+px:], 8)
		}
	}
	return true
}

// dequant makes the coefficients in their places of the levels in zigzag order.
func (b *block) dequant(qp, from int) {
	levels := *b
	*b = block{}
	v := &dequantV[qp%6]
	for i := from; i < 16; i++ {
		if levels[i] != 0 {
			at := zigzag[i]
			b[at] = levels[i] * v[quantAt[at]] << uint(qp/6)
		}
	}
}

// tokens are tokenLen and tokenBits the other way, by the next 16 bits (8 for chroma DC).
var tokens [4][]codeEntry

// codeEntry is what a code stands for and how long it is; 0 long is no code.
type codeEntry struct{ value, size uint8 }

func init() {
	for t := range tokens {
		width := uint(16)
		if t == 3 {
			width = 8
		}
		tokens[t] = make([]codeEntry, 1<<width)
		for v, size := range tokenLen[t] {
			if size == 0 {
				continue
			}
			from := int(tokenBits[t][v]) << (width - uint(size))
			for i := range 1 << (width - uint(size)) {
				tokens[t][from+i] = codeEntry{uint8(v), size}
			}
		}
	}
}

// peek shows the next n bits, 24 at most, and takes none.
func (r *bitReader) peek(n uint) uint32 {
	var v uint32
	for i := range 4 {
		v <<= 8
		if at := r.at>>3 + i; at < len(r.b) {
			v |= uint32(r.b[at])
		}
	}
	return v << uint(r.at&7) >> (32 - n)
}

// oneOf reads one of a few short codes and tells which.
func (r *bitReader) oneOf(sizes, codes []uint8) int {
	for i, size := range sizes {
		if r.peek(uint(size)) == uint32(codes[i]) {
			r.skip(int(size))
			return i
		}
	}
	return -1
}

// residual reads the levels that frame.residual wrote, in the same order.
func (r *bitReader) residual(lv []int, context int) (n int, ok bool) {
	t := 0
	switch {
	case context < 0:
		t = 3
	case context >= 8:
		t = -1
	case context >= 4:
		t = 2
	case context >= 2:
		t = 1
	}
	ones := 0
	if t < 0 {
		v := int(r.get(6))
		n, ones = v>>2+1, v&3
		if v == 3 {
			n, ones = 0, 0
		}
	} else {
		width := uint(16)
		if t == 3 {
			width = 8
		}
		c := tokens[t][r.peek(width)]
		if c.size == 0 {
			return 0, false
		}
		r.skip(int(c.size))
		n, ones = int(c.value>>2), int(c.value&3)
	}
	if n > len(lv) || ones > n || r.at > len(r.b)*8 {
		return 0, false
	}
	if n == 0 {
		return 0, true
	}

	var level [16]int // from the last one back
	for i := range ones {
		level[i] = 1 - 2*int(r.get(1))
	}
	size := uint(0)
	if n > 10 && ones < 3 {
		size = 1
	}
	for i := ones; i < n; i++ {
		prefix := uint(r.zeros())
		if prefix > 20 {
			return 0, false
		}
		code := 0
		switch {
		case prefix >= 15:
			code = 15<<size + int(r.get(prefix-3)) + 1<<(prefix-3) - 1<<12
			if size == 0 {
				code += 15
			}
		case size > 0:
			code = int(prefix)<<size | int(r.get(size))
		case prefix == 14:
			code = 14 + int(r.get(4))
		default:
			code = int(prefix)
		}
		if i == ones && ones < 3 {
			code += 2
		}
		l := code/2 + 1
		if code&1 != 0 {
			l = -(code + 1) / 2
		}
		level[i] = l
		if size == 0 {
			size = 1
		}
		if max(l, -l) > 3<<(size-1) && size < 6 {
			size++
		}
	}

	total := 0
	if n < len(lv) {
		if context < 0 {
			total = r.oneOf(zerosLenDC[n-1], zerosBitsDC[n-1])
		} else {
			total = r.oneOf(zerosLen[n-1], zerosBits[n-1])
		}
	}
	at := n - 1 + total
	if total < 0 || at >= len(lv) {
		return 0, false
	}
	for i := range n {
		lv[at] = level[i]
		if i == n-1 {
			break
		}
		run := 0
		if total > 0 {
			k := min(total, 7) - 1
			if run = r.oneOf(runLen[k], runBits[k]); run < 0 || run > total {
				return 0, false
			}
			total -= run
		}
		at -= 1 + run
	}
	return n, true
}

// The filter that smooths the edges of the blocks (8.7), for whole frames with one quantizer.
var (
	filterAlpha = [52]int{16: 4, 4, 5, 6, 7, 8, 9, 10, 12, 13, 15, 17, 20, 22, 25, 28, 32, 36, 40, 45, 50, 56, 63, 71, 80, 90, 101, 113,
		127, 144, 162, 182, 203, 226, 255, 255}
	filterBeta = [52]int{16: 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13, 14, 14, 15, 15, 16, 16,
		17, 17, 18, 18}
	filterClip = [52]int{17: 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 4, 4, 4, 5, 6, 6, 7, 8, 9, 10, 11, 13, 14, 16, 18, 20, 23, 25}
)

func (f *frame) deblock() {
	for my := range f.mh {
		for mx := range f.mw {
			for i := range 3 {
				n, qp := 16, f.qp
				if i > 0 {
					n, qp = 8, f.qpc
				}
				s := f.rec[i].stride
				at := my*n*s + mx*n
				for x := 0; x < n; x += 4 {
					if mx+x > 0 {
						f.rec[i].edge(at+x, 1, s, n, qp, x == 0, i == 0)
					}
				}
				for y := 0; y < n; y += 4 {
					if my+y > 0 {
						f.rec[i].edge(at+y*s, s, 1, n, qp, y == 0, i == 0)
					}
				}
			}
		}
	}
}

// edge filters n pixels beside an edge: across is the way over it, along the way to the next pixel. outer is the edge
// of a macroblock.
func (p plane) edge(at, across, along, n, qp int, outer, luma bool) {
	alpha, beta, limit := filterAlpha[qp], filterBeta[qp], filterClip[qp]
	abs := func(v int) int { return max(v, -v) }
	for range n {
		px := func(i int) int { return int(p.p[at+i*across]) }
		set := func(i, v int) { p.p[at+i*across] = byte(v) }
		p0, p1, q0, q1 := px(-1), px(-2), px(0), px(1)
		if abs(p0-q0) < alpha && abs(p1-p0) < beta && abs(q1-q0) < beta {
			switch {
			case outer && luma:
				p2, q2 := px(-3), px(2)
				near := abs(p0-q0) < alpha>>2+2
				if near && abs(p2-p0) < beta {
					set(-1, (p2+2*p1+2*p0+2*q0+q1+4)>>3)
					set(-2, (p2+p1+p0+q0+2)>>2)
					set(-3, (2*px(-4)+3*p2+p1+p0+q0+4)>>3)
				} else {
					set(-1, (2*p1+p0+q1+2)>>2)
				}
				if near && abs(q2-q0) < beta {
					set(0, (p1+2*p0+2*q0+2*q1+q2+4)>>3)
					set(1, (p0+q0+q1+q2+2)>>2)
					set(2, (2*px(3)+3*q2+q1+q0+p0+4)>>3)
				} else {
					set(0, (2*q1+q0+p1+2)>>2)
				}
			case outer:
				set(-1, (2*p1+p0+q1+2)>>2)
				set(0, (2*q1+q0+p1+2)>>2)
			default:
				tc := limit + 1
				if luma {
					tc = limit
					if p2 := px(-3); abs(p2-p0) < beta {
						tc++
						set(-2, p1+max(-limit, min(limit, (p2+(p0+q0+1)>>1-2*p1)>>1)))
					}
					if q2 := px(2); abs(q2-q0) < beta {
						tc++
						set(1, q1+max(-limit, min(limit, (q2+(p0+q0+1)>>1-2*q1)>>1)))
					}
				}
				d := max(-tc, min(tc, ((q0-p0)*4+p1-q1+4)>>3))
				set(-1, int(clip8(p0+d)))
				set(0, int(clip8(q0-d)))
			}
		}
		at += along
	}
}

// rgb is convert the other way. The colour of a pixel is mixed from the four samples around it.
func (f *frame) rgb() *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, f.w, f.h))
	S, cs := f.rec[0].stride, f.rec[1].stride
	cw, ch := (f.w+1)/2, (f.h+1)/2
	for y := range f.h {
		near := y / 2 // its own row of colour, then the other one beside it
		far := max(0, min(ch-1, near-1+y&1*2))
		row := out.Pix[y*out.Stride:]
		for x := range f.w {
			nx := x / 2
			fx := max(0, min(cw-1, nx-1+x&1*2))
			mix := func(p []byte) int {
				return 9*int(p[near*cs+nx]) + 3*int(p[near*cs+fx]) + 3*int(p[far*cs+nx]) + int(p[far*cs+fx]) - 16*128
			}
			l := (int(f.rec[0].p[y*S+x]) - 16) * 76309 // 65536 * 255/219
			cb, cr := mix(f.rec[1].p), mix(f.rec[2].p) // 16 times as big
			row[x*4] = clip8((l + 7343*cr + 1<<15) >> 16)
			row[x*4+1] = clip8((l - 873*cb - 2183*cr + 1<<15) >> 16)
			row[x*4+2] = clip8((l + 8653*cb + 1<<15) >> 16)
			row[x*4+3] = 255
		}
	}
	return out
}

// WAV wraps sound of 16 bits, little-endian with the channels in turn.
func WAV(pcm []byte, rate, channels int) []byte {
	le := binary.LittleEndian
	b := append(make([]byte, 0, 44+len(pcm)), "RIFF"...)
	b = le.AppendUint32(b, uint32(36+len(pcm)))
	b = append(b, "WAVEfmt "...)
	b = le.AppendUint32(b, 16)
	b = le.AppendUint16(b, 1)
	b = le.AppendUint16(b, uint16(channels))
	b = le.AppendUint32(b, uint32(rate))
	b = le.AppendUint32(b, uint32(rate*channels*2))
	b = le.AppendUint16(b, uint16(channels*2))
	b = le.AppendUint16(b, 16)
	b = append(b, "data"...)
	b = le.AppendUint32(b, uint32(len(pcm)))
	return append(b, pcm...)
}
