package clip

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
)

// flacHead is what a file begins with: its mark, and that the stream info is the only block.
const flacHead = "fLaC\x80\x00\x00\x22"

// File is the sound as a file of its own, with nothing about how it was made.
func (f *FLAC) File() []byte {
	b := append([]byte(flacHead), f.StreamInfo...)
	for _, x := range f.Frames {
		b = append(b, x...)
	}
	return b
}

// ReadFLAC reads what File made back into its PCM, no other files.
func ReadFLAC(file []byte) (pcm []byte, rate, channels int, err error) {
	if len(file) < len(flacHead)+34 || !strings.HasPrefix(string(file[:len(flacHead)]), flacHead) {
		return nil, 0, 0, errFLAC
	}
	info, rest := file[len(flacHead):len(flacHead)+34], file[len(flacHead)+34:]
	return decodeFLAC(info, func(n, channels int) ([]byte, [][]int32) {
		ch, size := flacSamples(rest, n, channels)
		if ch == nil {
			return nil, nil
		}
		frame := rest[:size]
		rest = rest[size:]
		return frame, ch
	})
}

// ReadWAV takes a WAV apart: the reverse of WAV, with whatever else is in the file left out. One of 24 bits is rounded to 16.
func ReadWAV(b []byte) (pcm []byte, rate, channels int, err error) {
	bad := errors.New("the sound is not a WAV of 16 or 24 bits")
	le, bits := binary.LittleEndian, 0
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, 0, bad
	}
	for b = b[12:]; len(b) >= 8; {
		id, size := string(b[:4]), int(le.Uint32(b[4:]))
		b = b[8:]
		if size > len(b) {
			if id != "data" {
				return nil, 0, 0, bad
			}
			size = len(b) // one written while it was made does not know
		}
		switch id {
		case "fmt ":
			if size < 16 || le.Uint16(b) != 1 && le.Uint16(b) != 0xFFFE {
				return nil, 0, 0, bad
			}
			channels, rate, bits = int(le.Uint16(b[2:])), int(le.Uint32(b[4:])), int(le.Uint16(b[14:]))
			if bits != 16 && bits != 24 {
				return nil, 0, 0, bad
			}
		case "data":
			if channels < 1 || rate < 1 {
				return nil, 0, 0, bad
			}
			pcm = b[:size-size%(bits/8*channels)]
			if bits == 24 {
				pcm = to16(pcm)
			}
			return pcm, rate, channels, nil
		}
		b = b[min(len(b), size+size&1):]
	}
	return nil, 0, 0, bad
}

func to16(b []byte) []byte {
	out := make([]byte, 0, len(b)/3*2)
	for ; len(b) >= 3; b = b[3:] {
		v := int(int8(b[2]))<<16 | int(b[1])<<8 | int(b[0])
		out = binary.LittleEndian.AppendUint16(out, uint16(int16(min(math.MaxInt16, (v+128)>>8))))
	}
	return out
}

// Mono turns a sound into one channel of another rate, as models that copy a voice want it.
func Mono(pcm []byte, rate, channels, to int) []byte {
	n := len(pcm) / 2 / channels
	x := make([]float64, n)
	for i := range x {
		for c := range channels {
			x[i] += float64(int16(binary.LittleEndian.Uint16(pcm[(i*channels+c)*2:])))
		}
		x[i] /= float64(channels)
	}
	if rate != to {
		x = resample(x, rate, to)
	}
	out := make([]byte, 0, len(x)*2)
	for _, v := range x {
		out = binary.LittleEndian.AppendUint16(out, uint16(int16(max(math.MinInt16, min(math.MaxInt16, math.Round(v))))))
	}
	return out
}

// resample draws a smooth line through the samples (a sinc with a window) without what the new rate cannot have.
func resample(x []float64, rate, to int) []float64 {
	const zeros = 16
	cut := min(1, float64(to)/float64(rate)) * 0.95
	half := zeros / cut
	out := make([]float64, len(x)*to/rate)
	for i := range out {
		at := float64(i) * float64(rate) / float64(to)
		var sum, weight float64
		for k := max(0, int(math.Ceil(at-half))); k <= min(len(x)-1, int(at+half)); k++ {
			d := float64(k) - at
			w := 0.5 + 0.5*math.Cos(math.Pi*d/half)
			if d != 0 {
				w *= math.Sin(math.Pi*d*cut) / (math.Pi * d * cut)
			}
			sum += w * x[k]
			weight += w
		}
		if weight != 0 {
			out[i] = sum / weight
		}
	}
	return out
}

// The picture of a sound: so big, with bars of so many pixels and gaps between them.
const (
	WaveWidth, WaveHeight = 720, 720 // square like the tiles, which show all of it
	waveBar, waveGap      = 6, 4
)

var (
	waveBack = color.RGBA{0x23, 0x26, 0x2b, 255}
	waveInk  = color.RGBA{0xa9, 0xb4, 0xc2, 255}
)

// Waveform draws how loud a sound is from its beginning to its end.
func Waveform(pcm []byte, channels int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, WaveWidth, WaveHeight))
	for i := 0; i < len(m.Pix); i += 4 {
		copy(m.Pix[i:], []byte{waveBack.R, waveBack.G, waveBack.B, 255})
	}
	const step = waveBar + waveGap
	const bars = WaveWidth / step
	n := len(pcm) / 2 / channels
	for b := range bars {
		peak := 0
		for i := b * n / bars * channels; i < (b+1)*n/bars*channels; i++ {
			v := int(int16(binary.LittleEndian.Uint16(pcm[i*2:])))
			peak = max(peak, v, -v)
		}
		// The root shows quiet parts too, as ears hear them.
		h := waveBar/2 + int(math.Sqrt(float64(peak)/32768)*(WaveHeight*0.47-waveBar/2))
		x := b*step + waveGap/2
		for y := WaveHeight/2 - h; y < WaveHeight/2+h; y++ {
			for i := range waveBar {
				m.SetRGBA(x+i, y, waveInk)
			}
		}
	}
	return m
}
