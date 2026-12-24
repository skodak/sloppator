package clip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"

	"github.com/abema/go-mp4"
)

// Clip is one of our own files, read back: its frames as they are, its sound as PCM.
type Clip struct {
	W, H, FPS int
	Frames    [][]byte
	Sound     []byte // 16 bits, little-endian, the channels in turn; nil = none
	Rate      int
	Channels  int
}

var errForeign = errors.New("this video was not made by Sloppator")

// Read reads a file of ours. Any other is refused: it may have frames that are not whole.
func Read(file []byte) (*Clip, error) {
	r := bytes.NewReader(file)
	traks, err := mp4.ExtractBox(r, nil, mp4.BoxPath{mp4.BoxTypeMoov(), mp4.BoxTypeTrak()})
	if err != nil || len(traks) == 0 || len(traks) > 2 {
		return nil, errForeign
	}
	c := &Clip{}
	for i, trak := range traks {
		stbl := mp4.BoxPath{mp4.BoxTypeMdia(), mp4.BoxTypeMinf(), mp4.BoxTypeStbl()}
		in := func(more ...mp4.BoxType) mp4.IBox {
			b, err := mp4.ExtractBoxWithPayload(r, trak, append(slices.Clone(stbl), more...))
			if err != nil || len(b) != 1 {
				return nil
			}
			return b[0].Payload
		}
		sizes, ok1 := in(mp4.BoxTypeStsz()).(*mp4.Stsz)
		runs, ok2 := in(mp4.BoxTypeStsc()).(*mp4.Stsc)
		places, ok3 := in(mp4.BoxTypeStco()).(*mp4.Stco)
		heads, err := mp4.ExtractBoxWithPayload(r, trak, mp4.BoxPath{mp4.BoxTypeMdia(), mp4.BoxTypeMdhd()})
		if err != nil || len(heads) != 1 || !ok1 || !ok2 || !ok3 {
			return nil, errForeign
		}
		samples, err := samplesOf(file, sizes, runs, places)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			avc, ok1 := in(mp4.BoxTypeStsd(), mp4.BoxTypeAvc1()).(*mp4.VisualSampleEntry)
			conf, ok2 := in(mp4.BoxTypeStsd(), mp4.BoxTypeAvc1(), mp4.BoxTypeAvcC()).(*mp4.AVCDecoderConfiguration)
			if !ok1 || !ok2 {
				return nil, errForeign
			}
			c.W, c.H, c.FPS = int(avc.Width), int(avc.Height), int(heads[0].Payload.(*mp4.Mdhd).Timescale)
			// Only what this encoder writes, so that the frames of all files go together.
			e, err := NewH264(c.W, c.H, c.FPS, DefaultQP)
			if err != nil || len(conf.SequenceParameterSets) != 1 || len(conf.PictureParameterSets) != 1 ||
				!bytes.Equal(conf.SequenceParameterSets[0].NALUnit, e.SPS()) || !bytes.Equal(conf.PictureParameterSets[0].NALUnit, e.PPS()) {
				return nil, errForeign
			}
			for _, s := range samples {
				if len(s) < 8 || int(binary.BigEndian.Uint32(s)) != len(s)-4 || s[4] != 0x65 {
					return nil, errForeign
				}
				c.Frames = append(c.Frames, s[4:])
			}
			continue
		}
		dfla, ok := in(mp4.BoxTypeStsd(), mp4.BoxTypeFLaC(), mp4.BoxTypeDfLa()).(*mp4.DfLa)
		if !ok || len(dfla.Blocks) != 38 {
			return nil, errForeign
		}
		if c.Sound, c.Rate, c.Channels, err = decodeFLAC(dfla.Blocks[4:], samples); err != nil {
			return nil, err
		}
	}
	if len(c.Frames) == 0 {
		return nil, errForeign
	}
	return c, nil
}

func samplesOf(file []byte, sizes *mp4.Stsz, runs *mp4.Stsc, places *mp4.Stco) ([][]byte, error) {
	var out [][]byte
	run := 0
	for i, at := range places.ChunkOffset {
		for run+1 < len(runs.Entries) && runs.Entries[run+1].FirstChunk <= uint32(i+1) {
			run++
		}
		if run >= len(runs.Entries) {
			return nil, errForeign
		}
		for range runs.Entries[run].SamplesPerChunk {
			if len(out) >= len(sizes.EntrySize) {
				return nil, errForeign
			}
			end := uint64(at) + uint64(sizes.EntrySize[len(out)])
			if end > uint64(len(file)) {
				return nil, errForeign
			}
			out = append(out, file[at:end])
			at = uint32(end)
		}
	}
	if len(out) != len(sizes.EntrySize) {
		return nil, errForeign
	}
	return out, nil
}

// blend is how long the sound of the first clip fades into that of the second, in milliseconds.
const blend = 120

// Join writes the first frames of a, up to and with number end, and then b from its number begin (both from
// 1), as one file. The frames are copied, so nothing is lost however often it is done.
func Join(w io.Writer, a, b *Clip, end, begin int) error {
	if a.W != b.W || a.H != b.H || a.FPS != b.FPS {
		return errors.New("the videos must have the same size")
	}
	if a.Sound != nil && b.Sound != nil && (a.Rate != b.Rate || a.Channels != b.Channels) {
		return errors.New("the sounds of the videos do not fit together")
	}
	if end < 1 || end > len(a.Frames) || begin < 1 || begin > len(b.Frames) {
		return errors.New("a video has no such frame")
	}
	e, err := NewH264(a.W, a.H, a.FPS, DefaultQP)
	if err != nil {
		return err
	}
	frames := slices.Concat(a.Frames[:end], b.Frames[begin-1:])
	// Two pictures in a row must differ in this number, or a player may take them for one.
	if last, first := idrID(frames[end-1]), idrID(frames[end]); last == first {
		next := first
		if end+1 < len(frames) {
			next = idrID(frames[end+1])
		}
		for id := range uint32(3) {
			if id != last && id != next {
				frames[end] = withIDR(frames[end], id)
				break
			}
		}
	}
	var sound *FLAC
	if a.Sound != nil || b.Sound != nil {
		rate, channels := max(a.Rate, b.Rate), max(a.Channels, b.Channels)
		if sound, err = NewFLAC(joinSound(a, b, end, begin, rate, channels), rate, channels); err != nil {
			return err
		}
	}
	return e.MP4(w, frames, sound)
}

// joinSound cuts the sounds where the pictures are cut. What a still has after its cut fades out while b fades
// in; a sound that is missing or shorter than its picture is silent there.
func joinSound(a, b *Clip, end, begin, rate, channels int) []byte {
	at := func(frames int) int { return int(int64(frames) * int64(rate) / int64(a.FPS)) } // in samples
	from, cut := at(begin-1), at(end)
	total := cut + at(len(b.Frames)) - from
	get := func(c *Clip, i, ch int) (int, bool) {
		if k := (i*channels + ch) * 2; i >= 0 && k+2 <= len(c.Sound) {
			return int(int16(binary.LittleEndian.Uint16(c.Sound[k:]))), true
		}
		return 0, false
	}
	n := rate * blend / 1000
	out := make([]byte, 0, total*channels*2)
	for i := range total {
		for ch := range channels {
			v := 0
			if i < cut {
				v, _ = get(a, i, ch)
			} else {
				v, _ = get(b, from+i-cut, ch)
				if k := i - cut; k < n {
					// The tail of a may be shorter: then it is out by its end.
					m := min(n, len(a.Sound)/2/channels-cut)
					if k < m {
						x, _ := get(a, i, ch)
						v = (v*k + x*(m-k)) / m
					}
				}
			}
			out = binary.LittleEndian.AppendUint16(out, uint16(int16(v)))
		}
	}
	return out
}

// The number idr_pic_id stands in the slice header after 13 bits that are the same in all our frames.
const idrAt = 13

func idrID(nal []byte) uint32 {
	r := &bitReader{b: unescape(nal[1:])}
	r.skip(idrAt)
	return r.ue()
}

// withIDR writes the frame with another number, which may move all bits after it.
func withIDR(frame []byte, id uint32) []byte {
	raw := unescape(frame[1:])
	last := len(raw) - 1 // the bits end with a one and zeros up to the byte
	for last > 0 && raw[last] == 0 {
		last--
	}
	zeros := 0
	for raw[last]>>zeros&1 == 0 {
		zeros++
	}
	bits := last*8 + 7 - zeros
	r, w := &bitReader{b: raw}, &bitWriter{b: make([]byte, 0, len(raw)+1)}
	w.put(r.get(idrAt), idrAt)
	r.ue()
	w.ue(id)
	for r.at < bits {
		n := uint(min(24, bits-r.at))
		w.put(r.get(n), n)
	}
	return nal(frame[0], w)
}

// unescape takes out the bytes that nal put in.
func unescape(b []byte) []byte {
	out := make([]byte, 0, len(b))
	zeros := 0
	for _, x := range b {
		if zeros >= 2 && x == 3 {
			zeros = 0
			continue
		}
		out = append(out, x)
		if x == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

// bitReader reads what bitWriter wrote. After the end come zeros, and over is set.
type bitReader struct {
	b    []byte
	at   int
	over bool
}

func (r *bitReader) get(n uint) (v uint32) {
	for range n {
		v <<= 1
		if i := r.at >> 3; i < len(r.b) {
			v |= uint32(r.b[i]>>(7-r.at&7)) & 1
		} else {
			r.over = true
		}
		r.at++
	}
	return v
}

func (r *bitReader) skip(n int) { r.at += n }

// zeros counts them up to the next one, which it takes too.
func (r *bitReader) zeros() (n uint32) {
	for !r.over && r.get(1) == 0 {
		n++
	}
	return n
}

func (r *bitReader) ue() uint32 {
	n := uint(min(31, r.zeros()))
	return 1<<n - 1 + r.get(n)
}

// signed reads a number in n bits.
func (r *bitReader) signed(n uint) int32 { return int32(r.get(n)<<(32-n)) >> (32 - n) }
