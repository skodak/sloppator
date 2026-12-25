package clip

import (
	"crypto/md5"
	"encoding/binary"
	"errors"
)

// FLAC is lossless sound, 16 bits.
type FLAC struct {
	StreamInfo []byte   // the block of that name, 34 bytes, without its header
	Frames     [][]byte // each has FLACBlock samples of each channel, the last one the rest
	Samples    int      // in each channel
	Rate       int
	Channels   int
}

const FLACBlock = 4096

// NewFLAC encodes PCM, little-endian with the channels in turn, as mlx-serve sends it.
func NewFLAC(pcm []byte, rate, channels int) (*FLAC, error) {
	if channels < 1 || channels > 2 || rate < 1 || rate > 655350 || len(pcm) == 0 || len(pcm)%(2*channels) != 0 {
		return nil, errors.New("clip: a sound that cannot be encoded")
	}
	f := &FLAC{Samples: len(pcm) / 2 / channels, Rate: rate, Channels: channels}
	low, high := 1<<24, 0
	for from := 0; from < f.Samples; from += FLACBlock {
		n := min(FLACBlock, f.Samples-from)
		ch := make([][]int32, channels)
		for c := range ch {
			ch[c] = make([]int32, n)
			for i := range n {
				ch[c][i] = int32(int16(binary.LittleEndian.Uint16(pcm[((from+i)*channels+c)*2:])))
			}
		}
		b := flacFrame(ch, from/FLACBlock, rate)
		low, high = min(low, len(b)), max(high, len(b))
		f.Frames = append(f.Frames, b)
	}
	w := &bitWriter{}
	w.put(FLACBlock, 16)
	w.put(FLACBlock, 16)
	w.put(uint32(low), 24)
	w.put(uint32(high), 24)
	w.put(uint32(rate), 20)
	w.put(uint32(channels-1), 3)
	w.put(16-1, 5)
	w.put(0, 4)
	w.put(uint32(f.Samples), 32)
	sum := md5.Sum(pcm)
	f.StreamInfo = append(w.b, sum[:]...)
	return f, nil
}

// flacRates are the rates a frame can name with their numbers.
var flacRates = map[int]uint32{88200: 1, 176400: 2, 192000: 3, 8000: 4, 16000: 5, 22050: 6, 24000: 7, 32000: 8, 44100: 9, 48000: 10, 96000: 11}

func flacFrame(ch [][]int32, number, rate int) []byte {
	n := len(ch[0])
	w := &bitWriter{}
	w.put(0xFFF8, 16)
	if n == FLACBlock {
		w.put(12, 4)
	} else {
		w.put(7, 4)
	}
	w.put(flacRates[rate], 4) // 0 is only in the stream info: QuickTime stays silent then
	assign := uint32(len(ch) - 1)
	depth := []uint{16, 16}
	if len(ch) == 2 {
		// Mostly the same on both sides: one of them and the difference, or the middle.
		mid, side := make([]int32, n), make([]int32, n)
		for i := range n {
			mid[i], side[i] = (ch[0][i]+ch[1][i])>>1, ch[0][i]-ch[1][i]
		}
		l, r, m, s := cost(ch[0]), cost(ch[1]), cost(mid), cost(side)
		switch min(l+r, l+s, r+s, m+s) {
		case l + r:
		case l + s:
			assign, ch, depth = 8, [][]int32{ch[0], side}, []uint{16, 17}
		case r + s:
			assign, ch, depth = 9, [][]int32{side, ch[1]}, []uint{17, 16}
		default:
			assign, ch, depth = 10, [][]int32{mid, side}, []uint{16, 17}
		}
	}
	w.put(assign, 4)
	w.put(4, 3) // 16 bits
	w.put(0, 1)
	w.utf8(uint32(number))
	if n != FLACBlock {
		w.put(uint32(n-1), 16)
	}
	w.put(uint32(crc(w.b, 0x07, 8)), 8)
	for c := range ch {
		w.subframe(ch[c], depth[c])
	}
	w.align()
	w.put(uint32(crc(w.b, 0x8005, 16)), 16)
	return w.b
}

// utf8 writes a number as UTF-8 does, also beyond Unicode.
func (w *bitWriter) utf8(v uint32) {
	if v < 0x80 {
		w.put(v, 8)
		return
	}
	more := uint(1)
	for more < 6 && v >= 1<<(5*more+6) {
		more++
	}
	w.put(0xFF<<(7-more)&0xFF|v>>(6*more), 8)
	for more > 0 {
		more--
		w.put(0x80|v>>(6*more)&0x3F, 8)
	}
}

func crc(b []byte, poly uint32, size uint) uint32 {
	var c uint32
	for _, x := range b {
		c ^= uint32(x) << (size - 8)
		for range 8 {
			c <<= 1
			if c>>size != 0 {
				c ^= 1<<size | poly
			}
		}
	}
	return c
}

// differences takes each sample from the one before, order times.
func differences(x []int32, order int) []int32 {
	d := append([]int32(nil), x...)
	for o := 1; o <= order; o++ {
		for i := len(d) - 1; i >= o; i-- {
			d[i] -= d[i-1]
		}
	}
	return d
}

func bestOrder(x []int32) (order int, d []int32, sum uint64) {
	sum = 1 << 63
	for o := 0; o <= min(4, len(x)-1); o++ {
		e := differences(x, o)
		s := uint64(0)
		for _, v := range e[o:] {
			s += uint64(zig(v))
		}
		if s < sum {
			order, d, sum = o, e, s
		}
	}
	return order, d, sum
}

func cost(x []int32) uint64 {
	_, _, sum := bestOrder(x)
	return sum
}

func zig(v int32) uint32 { return uint32(v<<1) ^ uint32(v>>31) }

func (w *bitWriter) subframe(x []int32, depth uint) {
	order, d, sum := bestOrder(x)
	if order == 0 && sum == 0 { // silence
		w.put(0, 8)
		w.put(0, depth)
		return
	}
	// Parts of 256 samples, each with its own Rice parameter.
	parts := uint(0)
	if len(x) == FLACBlock {
		parts = 4
	}
	size := len(x) >> parts
	var k [16]uint
	total := uint64(8 + uint(order)*depth + 6)
	for p := range 1 << parts {
		part := d[max(order, p*size) : (p+1)*size]
		best := uint64(1) << 63
		for try := uint(0); try < 15; try++ {
			bits := uint64(len(part)) * uint64(1+try)
			for _, v := range part {
				bits += uint64(zig(v) >> try)
			}
			if bits < best {
				best, k[p] = bits, try
			}
		}
		total += best + 4
	}
	if total >= uint64(8+uint(len(x))*depth) { // noise: as it is
		w.put(1<<1, 8)
		for _, v := range x {
			w.put(uint32(v), depth)
		}
		return
	}
	w.put(uint32(8+order)<<1, 8)
	for _, v := range x[:order] {
		w.put(uint32(v), depth)
	}
	w.put(0, 2)
	w.put(uint32(parts), 4)
	for p := range 1 << parts {
		w.put(uint32(k[p]), 4)
		for _, v := range d[max(order, p*size) : (p+1)*size] {
			z := zig(v)
			for q := z >> k[p]; ; q -= 32 {
				if q < 32 {
					w.put(1, uint(q)+1)
					break
				}
				w.put(0, 32)
			}
			w.put(z, k[p])
		}
	}
}

var errFLAC = errors.New("the sound cannot be read")

// decodeFLAC turns what NewFLAC made back into its PCM: only the kinds of frames that it makes. next gives each frame with
// its samples, n of each channel, or nil.
func decodeFLAC(info []byte, next func(n, channels int) ([]byte, [][]int32)) (pcm []byte, rate, channels int, err error) {
	r := &bitReader{b: info}
	if r.get(16) != FLACBlock {
		return nil, 0, 0, errFLAC
	}
	r.skip(16 + 24 + 24)
	rate, channels = int(r.get(20)), int(r.get(3))+1
	r.skip(5 + 4)
	samples := int(r.get(32))
	if channels > 2 || rate == 0 {
		return nil, 0, 0, errFLAC
	}
	for left := samples; left > 0; left -= FLACBlock {
		n := min(FLACBlock, left)
		f, ch := next(n, channels)
		if ch == nil || crc(f, 0x8005, 16) != 0 {
			return nil, 0, 0, errFLAC
		}
		for k := range n {
			for c := range ch {
				pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(ch[c][k])))
			}
		}
	}
	if sum := md5.Sum(pcm); string(sum[:]) != string(info[18:34]) {
		return nil, 0, 0, errFLAC
	}
	return pcm, rate, channels, nil
}

// inTurn gives decodeFLAC frames that are apart already.
func inTurn(frames [][]byte) func(n, channels int) ([]byte, [][]int32) {
	return func(n, channels int) ([]byte, [][]int32) {
		if len(frames) == 0 {
			return nil, nil
		}
		f := frames[0]
		frames = frames[1:]
		ch, size := flacSamples(f, n, channels)
		if size != len(f) {
			return nil, nil
		}
		return f, ch
	}
}

// flacSamples reads the frame that b begins with, n samples of each channel, and tells how long it is; nil if it cannot be.
func flacSamples(b []byte, n, channels int) (ch [][]int32, size int) {
	r := &bitReader{b: b}
	r.skip(16)
	block := r.get(4)
	r.skip(4)
	assign := r.get(4)
	r.skip(4)
	for more := r.get(8); more&0xC0 == 0xC0; more = more << 1 & 0xFF { // the number, as UTF-8
		r.skip(8)
	}
	if block == 7 {
		r.skip(16)
	}
	r.skip(8)
	ch = make([][]int32, channels)
	for c := range ch {
		depth := uint(16)
		if assign == 9 && c == 0 || (assign == 8 || assign == 10) && c == 1 {
			depth = 17
		}
		if ch[c] = r.subframe(n, depth); ch[c] == nil {
			return nil, 0
		}
	}
	size = (r.at+7)/8 + 2
	if size > len(b) || channels == 1 && assign > 7 {
		return nil, 0
	}
	for k := range n {
		switch assign {
		case 8:
			ch[1][k] = ch[0][k] - ch[1][k]
		case 9:
			ch[0][k] += ch[1][k]
		case 10:
			side := ch[1][k]
			sum := ch[0][k]<<1 | side&1
			ch[0][k], ch[1][k] = (sum+side)>>1, (sum-side)>>1
		}
	}
	return ch, size
}

func (r *bitReader) subframe(n int, depth uint) []int32 {
	x := make([]int32, n)
	kind := r.get(8) >> 1
	switch {
	case kind == 0:
		v := r.signed(depth)
		for i := range x {
			x[i] = v
		}
	case kind == 1:
		for i := range x {
			x[i] = r.signed(depth)
		}
	case kind >= 8 && kind <= 12:
		order := int(kind - 8)
		if order > n {
			return nil
		}
		for i := range order {
			x[i] = r.signed(depth)
		}
		if r.get(2) != 0 {
			return nil
		}
		parts := r.get(4)
		size := n >> parts
		for p := range 1 << parts {
			k := uint(r.get(4))
			for i := max(order, p*size); i < (p+1)*size; i++ {
				z := r.zeros()<<k | r.get(k)
				x[i] = int32(z>>1) ^ -int32(z&1)
			}
		}
		for i := order; i < n; i++ {
			switch order {
			case 1:
				x[i] += x[i-1]
			case 2:
				x[i] += 2*x[i-1] - x[i-2]
			case 3:
				x[i] += 3*x[i-1] - 3*x[i-2] + x[i-3]
			case 4:
				x[i] += 4*x[i-1] - 6*x[i-2] + 4*x[i-3] - x[i-4]
			}
		}
	default:
		return nil
	}
	if r.over {
		return nil
	}
	return x
}
