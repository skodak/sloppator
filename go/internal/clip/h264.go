// Package clip makes the parts of a video file from what mlx-serve sends: raw pictures and
// raw sound. No cgo and no other program.
//
// The picture is H.264, Constrained Baseline: every frame is whole (an IDR picture, intra
// prediction only), so any of them can be shown, cut at or taken out without the others, and
// they are made in parallel. The sound is FLAC (flac.go).
package clip

import (
	"errors"
	"math/bits"
)

// H264 encodes pictures of one size. Its methods can run at the same time.
type H264 struct {
	w, h   int // as given
	mw, mh int // in macroblocks
	fps    int
	qp     int
	level  int
}

// DefaultQP is hard to tell from the original; 6 more is about half the size.
const DefaultQP = 22

// levels of H.264 (table A-1): macroblocks in a second, in a frame, kbit/s.
var levels = []struct{ level, rate, frame, kbits int }{
	{30, 40500, 1620, 10000}, {31, 108000, 3600, 14000}, {40, 245760, 8192, 20000}, {41, 245760, 8192, 50000},
	{42, 522240, 8704, 50000}, {50, 589824, 22080, 135000}, {51, 983040, 36864, 240000}, {52, 2073600, 36864, 240000},
}

// NewH264 takes the size in pixels, both even, the frames in a second and the quality: a
// quantizer from 0 (best) to 51.
func NewH264(w, h, fps, qp int) (*H264, error) {
	if w < 16 || h < 16 || w%2 != 0 || h%2 != 0 || fps < 1 || fps > 240 || qp < 0 || qp > 51 {
		return nil, errors.New("clip: a size, rate or quality that cannot be encoded")
	}
	e := &H264{w: w, h: h, mw: (w + 15) / 16, mh: (h + 15) / 16, fps: fps, qp: qp}
	mbs := e.mw * e.mh
	for _, l := range levels {
		// Whole frames are big: some 4 bits for a pixel at the most in practice.
		if mbs <= l.frame && mbs*fps <= l.rate && mbs*256*fps*2/1000 <= l.kbits && e.mw*e.mw <= 8*l.frame && e.mh*e.mh <= 8*l.frame {
			e.level = l.level
			return e, nil
		}
	}
	if mbs > 36864 || e.mw*e.mw > 8*36864 || e.mh*e.mh > 8*36864 {
		return nil, errors.New("clip: the picture is too big")
	}
	e.level = 52
	return e, nil
}

// SPS and PPS are the parameter sets, as NAL units without a start code or length.
func (e *H264) SPS() []byte {
	w := &bitWriter{}
	w.put(66, 8)   // profile_idc: Baseline
	w.put(0xC0, 8) // constraint_set0 and 1: Constrained Baseline
	w.put(uint32(e.level), 8)
	w.ue(0) // seq_parameter_set_id
	w.ue(0) // log2_max_frame_num - 4
	w.ue(2) // pic_order_cnt_type: shown in the order they come
	w.ue(0) // max_num_ref_frames
	w.flag(false)
	w.ue(uint32(e.mw - 1))
	w.ue(uint32(e.mh - 1))
	w.flag(true) // frame_mbs_only
	w.flag(true) // direct_8x8_inference
	right, bottom := (e.mw*16-e.w)/2, (e.mh*16-e.h)/2
	w.flag(right+bottom > 0)
	if right+bottom > 0 {
		w.ue(0)
		w.ue(uint32(right))
		w.ue(0)
		w.ue(uint32(bottom))
	}
	w.flag(true)  // VUI
	w.flag(true)  // aspect ratio
	w.put(1, 8)   // square pixels
	w.flag(false) // overscan
	w.flag(true)  // video signal
	w.put(5, 3)   // unspecified format
	w.flag(false) // limited range
	w.flag(true)
	w.put(1, 8) // BT.709 primaries, transfer and matrix
	w.put(1, 8)
	w.put(1, 8)
	w.flag(true) // chroma samples in the middle of their four pixels
	w.ue(1)
	w.ue(1)
	w.flag(true) // timing: two ticks for a frame
	w.put(1, 32)
	w.put(uint32(2*e.fps), 32)
	w.flag(true)
	w.flag(false) // no HRD
	w.flag(false)
	w.flag(false)
	w.flag(true) // bitstream restriction: nothing is held back
	w.flag(true)
	w.ue(0)
	w.ue(0)
	w.ue(16)
	w.ue(16)
	w.ue(0) // max_num_reorder_frames
	w.ue(0) // max_dec_frame_buffering
	return nal(0x67, w)
}

func (e *H264) PPS() []byte {
	w := &bitWriter{}
	w.ue(0)
	w.ue(0)
	w.flag(false) // CAVLC
	w.flag(false)
	w.ue(0) // one slice group
	w.ue(0)
	w.ue(0)
	w.flag(false)
	w.put(0, 2)
	w.se(e.qp - 26)
	w.se(0)
	w.se(0)       // chroma_qp_index_offset
	w.flag(false) // the deblocking filter works as it does without being told
	w.flag(false)
	w.flag(false)
	return nal(0x68, w)
}

// nal ends the bits and wraps them (7.3.1): no start code may show up inside.
func nal(head byte, w *bitWriter) []byte {
	w.put(1, 1)
	w.align()
	out := make([]byte, 1, len(w.b)+len(w.b)/64+8)
	out[0] = head
	zeros := 0
	for _, b := range w.b {
		if zeros == 2 && b <= 3 {
			out, zeros = append(out, 3), 0
		}
		out = append(out, b)
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

// plane is one of the three colours of a picture.
type plane struct {
	p      []byte
	stride int
}

// frame is the state of one picture while it is encoded.
type frame struct {
	*H264
	bw       *bitWriter
	src, rec [3]plane
	nnz      [3][]uint8 // coefficients of each 4x4 block, for the context of the next ones
	modes    []int8     // prediction of each 4x4 block of luma; 2 (DC) in a 16x16 one
	qpc      int
	lambda   int
}

// Frame encodes picture number n (0, 1, …), as w*h*3 bytes of RGB, into one NAL unit
// without a start code or length.
func (e *H264) Frame(rgb []byte, n int) ([]byte, error) {
	if len(rgb) != e.w*e.h*3 {
		return nil, errors.New("clip: the picture has another size")
	}
	return nal(0x65, e.encode(rgb, n).bw), nil
}

func (e *H264) encode(rgb []byte, n int) *frame {
	f := e.newFrame()
	f.bw = &bitWriter{b: make([]byte, 0, e.w*e.h/4)}
	f.lambda = max(1, 1<<uint(max(0, e.qp-12)/6))
	for i, r := range f.rec {
		f.src[i] = plane{make([]byte, len(r.p)), r.stride}
	}
	f.convert(rgb)

	// slice_header
	f.bw.ue(0)
	f.bw.ue(7) // I, all of the picture
	f.bw.ue(0)
	f.bw.put(0, 4)         // frame_num
	f.bw.ue(uint32(n & 1)) // idr_pic_id: another one than in the picture before
	f.bw.flag(false)       // no_output_of_prior_pics
	f.bw.flag(false)       // long_term_reference
	f.bw.se(0)             // slice_qp_delta
	for my := range e.mh {
		for mx := range e.mw {
			f.macroblock(mx, my)
		}
	}
	return f
}

// convert makes BT.709 in limited range, with half the colour in both directions. What is
// over the edge repeats it.
func (f *frame) convert(rgb []byte) {
	W, H := f.mw*16, f.mh*16
	at := func(x, y int) (r, g, b int) {
		i := (min(y, f.h-1)*f.w + min(x, f.w-1)) * 3
		return int(rgb[i]), int(rgb[i+1]), int(rgb[i+2])
	}
	for y := 0; y < H; y += 2 {
		for x := 0; x < W; x += 2 {
			var r, g, b int
			for j := range 4 {
				px, py := x+j&1, y+j>>1
				r1, g1, b1 := at(px, py)
				f.src[0].p[py*W+px] = byte((11966*r1+40254*g1+4064*b1+1<<15)>>16 + 16)
				r, g, b = r+r1, g+g1, b+b1
			}
			i := y/2*(W/2) + x/2
			f.src[1].p[i] = clip8((-6596*r-22189*g+28784*b+1<<17)>>18 + 128)
			f.src[2].p[i] = clip8((28784*r-26145*g-2639*b+1<<17)>>18 + 128)
		}
	}
}

func clip8(v int) byte { return byte(max(0, min(255, v))) }

func chromaQP(qp int) int {
	if qp < 30 {
		return qp
	}
	return []int{29, 30, 31, 32, 32, 33, 34, 34, 35, 35, 36, 36, 37, 37, 37, 38, 38, 38, 39, 39, 39, 39}[qp-30]
}

// Quantizer and dequantizer of the three places in a block: both even, both odd, others.
var (
	quantMF   = [6][3]int{{13107, 5243, 8066}, {11916, 4660, 7490}, {10082, 4194, 6554}, {9362, 3647, 5825}, {8192, 3355, 5243}, {7282, 2893, 4559}}
	dequantV  = [6][3]int{{10, 16, 13}, {11, 18, 14}, {13, 20, 16}, {14, 23, 18}, {16, 25, 20}, {18, 29, 23}}
	quantAt   = [16]int{0, 2, 0, 2, 2, 1, 2, 1, 0, 2, 0, 2, 2, 1, 2, 1}
	zigzag    = [16]int{0, 1, 4, 8, 5, 2, 3, 6, 9, 12, 13, 10, 7, 11, 14, 15}
	blockX    = [16]int{0, 1, 0, 1, 2, 3, 2, 3, 0, 1, 0, 1, 2, 3, 2, 3} // of the 16 blocks in their order
	blockY    = [16]int{0, 0, 1, 1, 0, 0, 1, 1, 2, 2, 3, 3, 2, 2, 3, 3}
	intraCode [48]uint32 // coded_block_pattern of a 4x4 macroblock to its code (table 9-4)
	intraCBP  [48]int    // and back
)

func init() {
	for code, cbp := range []int{47, 31, 15, 0, 23, 27, 29, 30, 7, 11, 13, 14, 39, 43, 45, 46, 16, 3, 5, 10, 12, 19, 21, 26,
		28, 35, 37, 42, 44, 1, 2, 4, 8, 17, 18, 20, 24, 6, 9, 22, 25, 32, 33, 34, 36, 40, 38, 41} {
		intraCode[cbp], intraCBP[code] = uint32(code), cbp
	}
}

type block [16]int

// transform is the forward one of a 4x4 block.
func (b *block) transform() {
	for i := 0; i < 16; i += 4 {
		s0, s1, d0, d1 := b[i]+b[i+3], b[i+1]+b[i+2], b[i]-b[i+3], b[i+1]-b[i+2]
		b[i], b[i+1], b[i+2], b[i+3] = s0+s1, 2*d0+d1, s0-s1, d0-2*d1
	}
	for i := range 4 {
		s0, s1, d0, d1 := b[i]+b[i+12], b[i+4]+b[i+8], b[i]-b[i+12], b[i+4]-b[i+8]
		b[i], b[i+4], b[i+8], b[i+12] = s0+s1, 2*d0+d1, s0-s1, d0-2*d1
	}
}

// inverse is what every decoder does, to the bit.
func (b *block) inverse() {
	for i := 0; i < 16; i += 4 {
		e0, e1, e2, e3 := b[i]+b[i+2], b[i]-b[i+2], b[i+1]>>1-b[i+3], b[i+1]+b[i+3]>>1
		b[i], b[i+1], b[i+2], b[i+3] = e0+e3, e1+e2, e1-e2, e0-e3
	}
	for i := range 4 {
		e0, e1, e2, e3 := b[i]+b[i+8], b[i]-b[i+8], b[i+4]>>1-b[i+12], b[i+4]+b[i+12]>>1
		b[i], b[i+4], b[i+8], b[i+12] = (e0+e3+32)>>6, (e1+e2+32)>>6, (e1-e2+32)>>6, (e0-e3+32)>>6
	}
}

// quant leaves the levels in out, in zigzag order, and what a decoder makes of them in b;
// from is 1 where the DC goes another way. It returns how many are not zero.
func (b *block) quant(qp, from int, out *[16]int) (n int) {
	shift, mf, v := uint(15+qp/6), &quantMF[qp%6], &dequantV[qp%6]
	round := 1 << shift / 3
	for i := from; i < 16; i++ {
		at := zigzag[i]
		k := quantAt[at]
		c := b[at]
		l := (max(c, -c)*mf[k] + round) >> shift
		if l == 0 {
			b[at], out[i] = 0, 0
			continue
		}
		if c < 0 {
			l = -l
		}
		n++
		out[i] = l
		b[at] = l * v[k] << uint(qp/6)
	}
	return n
}

// satd tells how much a difference costs: the sum of its Hadamard transform.
func satd(src []byte, ss int, pred []byte, ps int) int {
	var t [16]int
	for y := range 4 {
		s, p := src[y*ss:y*ss+4], pred[y*ps:y*ps+4]
		a, b, c, d := int(s[0])-int(p[0]), int(s[1])-int(p[1]), int(s[2])-int(p[2]), int(s[3])-int(p[3])
		e, f, g, h := a+b, a-b, c+d, c-d
		t[y*4], t[y*4+1], t[y*4+2], t[y*4+3] = e+g, f+h, e-g, f-h
	}
	sum := 0
	for x := range 4 {
		a, b, c, d := t[x], t[x+4], t[x+8], t[x+12]
		e, f, g, h := a+b, a-b, c+d, c-d
		for _, v := range [4]int{e + g, f + h, e - g, f - h} {
			sum += max(v, -v)
		}
	}
	return sum / 2
}

func (f *frame) macroblock(mx, my int) {
	S := f.src[0].stride
	at := my*16*S + mx*16
	bs := f.mw * 4 // blocks in a row
	first := my*4*bs + mx*4

	// Luma as one, with the best of its four predictions.
	var pred16 [256]byte
	mode16, cost16 := f.best16(mx, my, &pred16)

	// Or in 16 blocks. They need each other's result, so that is made on the way.
	var lv4 [16][16]int
	var n4 [16]int
	var modes4 [16]int
	cost4 := 24 * f.lambda
	for i := range 16 {
		x, y := mx*4+blockX[i], my*4+blockY[i]
		likely := f.likely(x, y)
		p := y*4*S + x*4
		var preds [9][16]byte
		ok := f.predict4(x, y, i, &preds)
		best, cost := 0, 1<<30
		for m := range 9 {
			if ok>>uint(m)&1 == 0 {
				continue
			}
			c := satd(f.src[0].p[p:], S, preds[m][:], 4) + 4*f.lambda
			if m == likely {
				c -= 3 * f.lambda
			}
			if c < cost {
				best, cost = m, c
			}
		}
		cost4 += cost
		if cost4 >= cost16 {
			break
		}
		modes4[i] = best
		f.modes[y*bs+x] = int8(best)
		b := diff(f.src[0].p[p:], S, preds[best][:], 4)
		b.transform()
		n4[i] = b.quant(f.qp, 0, &lv4[i])
		b.inverse()
		b.add(f.rec[0].p[p:], S, preds[best][:], 4)
	}

	chroma := f.chroma(mx, my)
	if cost4 < cost16 {
		cbp := chroma.cbp << 4
		for i, n := range n4 {
			if n > 0 {
				cbp |= 1 << uint(i/4)
			}
		}
		f.bw.ue(0)
		for i := range 16 {
			likely := f.likely(mx*4+blockX[i], my*4+blockY[i])
			m := modes4[i]
			f.bw.flag(m == likely)
			if m > likely {
				m--
			}
			if modes4[i] != likely {
				f.bw.put(uint32(m), 3)
			}
		}
		f.bw.ue(uint32(chroma.mode))
		f.bw.ue(intraCode[cbp])
		if cbp > 0 {
			f.bw.se(0)
		}
		for i := range 16 {
			b := first + blockY[i]*bs + blockX[i]
			if cbp>>uint(i/4)&1 != 0 {
				f.residual(lv4[i][:], n4[i], f.context(0, mx*4+blockX[i], my*4+blockY[i]))
			}
			f.nnz[0][b] = uint8(n4[i])
		}
	} else {
		f.luma16(mx, my, at, mode16, &pred16, chroma)
	}
	chroma.write(f, mx, my)
}

// best16 chooses the prediction of a whole macroblock.
func (f *frame) best16(mx, my int, best *[256]byte) (mode, cost int) {
	S := f.src[0].stride
	at := my*16*S + mx*16
	cost = 1 << 30
	var p [256]byte
	for m := range 4 {
		if !predict(f.rec[0], mx, my, 16, m, p[:]) {
			continue
		}
		c := 2 * f.lambda
		for y := 0; y < 16; y += 4 {
			for x := 0; x < 16; x += 4 {
				c += satd(f.src[0].p[at+y*S+x:], S, p[y*16+x:], 16)
			}
		}
		if c < cost {
			mode, cost, *best = m, c, p
		}
	}
	return mode, cost
}

// luma16 writes the macroblock with luma as one: the DC of its blocks go on their own.
func (f *frame) luma16(mx, my, at, mode int, pred *[256]byte, chroma *chromaMB) {
	S, bs := f.src[0].stride, f.mw*4
	var blocks [16]block
	var lv [16][16]int
	var n [16]int
	var dc block
	any := false
	for i := range 16 {
		x, y := blockX[i], blockY[i]
		blocks[i] = diff(f.src[0].p[at+y*4*S+x*4:], S, pred[y*64+x*4:], 16)
		blocks[i].transform()
		dc[y*4+x] = blocks[i][0]
		n[i] = blocks[i].quant(f.qp, 1, &lv[i])
		any = any || n[i] > 0
	}
	hadamard(&dc)
	var ldc [16]int
	ndc := 0
	shift := uint(16 + f.qp/6)
	for i, at := range zigzag {
		c := dc[at] / 2
		l := (max(c, -c)*quantMF[f.qp%6][0] + 1<<shift/3) >> shift
		if c < 0 {
			l = -l
		}
		if l != 0 {
			ndc++
		}
		ldc[i], dc[at] = l, l
	}
	f.dequantDC(&dc)

	t := 1 + mode + 4*chroma.cbp
	if any {
		t += 12
	}
	f.bw.ue(uint32(t))
	f.bw.ue(uint32(chroma.mode))
	f.bw.se(0)
	f.residual(ldc[:], ndc, f.context(0, mx*4, my*4))
	for i := range 16 {
		x, y := mx*4+blockX[i], my*4+blockY[i]
		if any {
			f.residual(lv[i][1:], n[i], f.context(0, x, y))
		}
		f.nnz[0][y*bs+x] = uint8(n[i])
		f.modes[y*bs+x] = 2
		b := &blocks[i]
		b[0] = dc[blockY[i]*4+blockX[i]]
		b.inverse()
		b.add(f.rec[0].p[y*4*S+x*4:], S, pred[blockY[i]*64+blockX[i]*4:], 16)
	}
}

// dequantDC makes the DC of the 16 blocks from their levels.
func (f *frame) dequantDC(dc *block) {
	hadamard(dc)
	v := dequantV[f.qp%6][0] * 16
	for i := range dc {
		if f.qp >= 36 {
			dc[i] = dc[i] * v << uint(f.qp/6-6)
		} else {
			dc[i] = (dc[i]*v + 1<<uint(5-f.qp/6)) >> uint(6-f.qp/6)
		}
	}
}

func hadamard(b *block) {
	for i := 0; i < 16; i += 4 {
		s0, s1, d0, d1 := b[i]+b[i+3], b[i+1]+b[i+2], b[i]-b[i+3], b[i+1]-b[i+2]
		b[i], b[i+1], b[i+2], b[i+3] = s0+s1, d0+d1, s0-s1, d0-d1
	}
	for i := range 4 {
		s0, s1, d0, d1 := b[i]+b[i+12], b[i+4]+b[i+8], b[i]-b[i+12], b[i+4]-b[i+8]
		b[i], b[i+4], b[i+8], b[i+12] = s0+s1, d0+d1, s0-s1, d0-d1
	}
}

// chromaMB is the colour of a macroblock, ready to be written.
type chromaMB struct {
	mode, cbp int // cbp: 0 nothing, 1 only the DC, 2 all
	dc        [2][4]int
	ndc       [2]int
	lv        [2][4][16]int
	n         [2][4]int
}

func (f *frame) chroma(mx, my int) *chromaMB {
	c := &chromaMB{}
	S := f.src[1].stride
	at := my*8*S + mx*8
	var best [2][64]byte
	cost := 1 << 30
	for m := range 4 {
		var p [2][64]byte
		if !predictChroma(f.rec[1], mx, my, m, p[0][:]) || !predictChroma(f.rec[2], mx, my, m, p[1][:]) {
			continue
		}
		sum := f.lambda * bits.Len(uint(m+1)) * 2
		for i := range 2 {
			for y := 0; y < 8; y += 4 {
				for x := 0; x < 8; x += 4 {
					sum += satd(f.src[1+i].p[at+y*S+x:], S, p[i][y*8+x:], 8)
				}
			}
		}
		if sum < cost {
			c.mode, cost, best = m, sum, p
		}
	}
	mf := quantMF[f.qpc%6][0]
	shift := uint(16 + f.qpc/6)
	for i := range 2 {
		var blocks [4]block
		var d [4]int
		for b := range 4 {
			x, y := b&1*4, b>>1*4
			blocks[b] = diff(f.src[1+i].p[at+y*S+x:], S, best[i][y*8+x:], 8)
			blocks[b].transform()
			d[b] = blocks[b][0]
			if c.n[i][b] = blocks[b].quant(f.qpc, 1, &c.lv[i][b]); c.n[i][b] > 0 {
				c.cbp = 2
			}
		}
		d = [4]int{d[0] + d[1] + d[2] + d[3], d[0] - d[1] + d[2] - d[3], d[0] + d[1] - d[2] - d[3], d[0] - d[1] - d[2] + d[3]}
		for b := range d {
			l := (max(d[b], -d[b])*mf + 1<<shift/3) >> shift
			if d[b] < 0 {
				l = -l
			}
			if l != 0 {
				c.ndc[i]++
				c.cbp = max(c.cbp, 1)
			}
			c.dc[i][b], d[b] = l, l
		}
		f.dequantChromaDC(&d)
		for b := range 4 {
			x, y := b&1*4, b>>1*4
			blocks[b][0] = d[b]
			blocks[b].inverse()
			blocks[b].add(f.rec[1+i].p[at+y*S+x:], S, best[i][y*8+x:], 8)
		}
	}
	return c
}

// dequantChromaDC makes the DC of the four blocks of one colour from their levels.
func (f *frame) dequantChromaDC(d *[4]int) {
	*d = [4]int{d[0] + d[1] + d[2] + d[3], d[0] - d[1] + d[2] - d[3], d[0] + d[1] - d[2] - d[3], d[0] - d[1] - d[2] + d[3]}
	for i := range d {
		d[i] = d[i] * dequantV[f.qpc%6][0] * 16 << uint(f.qpc/6) >> 5
	}
}

func (c *chromaMB) write(f *frame, mx, my int) {
	if c.cbp > 0 {
		for i := range 2 {
			f.residual(c.dc[i][:], c.ndc[i], -1)
		}
	}
	for i := range 2 {
		for b := range 4 {
			x, y := mx*2+b&1, my*2+b>>1
			if c.cbp == 2 {
				f.residual(c.lv[i][b][1:], c.n[i][b], f.context(1+i, x, y))
			}
			f.nnz[1+i][y*f.mw*2+x] = uint8(c.n[i][b])
		}
	}
}

func diff(src []byte, ss int, pred []byte, ps int) (b block) {
	for y := range 4 {
		for x := range 4 {
			b[y*4+x] = int(src[y*ss+x]) - int(pred[y*ps+x])
		}
	}
	return b
}

// add makes the picture of a decoder, which the next predictions start from.
func (b *block) add(rec []byte, rs int, pred []byte, ps int) {
	for y := range 4 {
		for x := range 4 {
			rec[y*rs+x] = clip8(int(pred[y*ps+x]) + b[y*4+x])
		}
	}
}
