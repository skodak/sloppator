package clip

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand"
	"testing"
)

func noisy(n, channels int) []byte {
	r := rand.New(rand.NewSource(7))
	var pcm []byte
	for i := range n {
		for c := range channels {
			v := 9000*math.Sin(float64(i)/(20+float64(c))) + float64(r.Intn(600)) + 20000*math.Sin(float64(i)/900)
			if i > n/2 && i < n/2+5000 {
				v = 0
			}
			pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(v)))
		}
	}
	return pcm
}

func TestFLACFile(t *testing.T) {
	for _, channels := range []int{1, 2} {
		for _, n := range []int{1, 300, FLACBlock, 3*FLACBlock + 17, 60000} {
			pcm := noisy(n, channels)
			f, err := NewFLAC(pcm, 44100, channels)
			if err != nil {
				t.Fatal(err)
			}
			file := f.File()
			got, rate, ch, err := ReadFLAC(file)
			if err != nil || rate != 44100 || ch != channels || !bytes.Equal(got, pcm) {
				t.Errorf("%d samples of %d channels: %v, %d Hz, %d channels, same %v", n, channels, err, rate, ch, bytes.Equal(got, pcm))
			}
			for _, bad := range [][]byte{nil, file[:len(file)-1], file[:20], append(append([]byte{}, file[:len(file)-3]...), 1, 2, 3)} {
				if _, _, _, err := ReadFLAC(bad); err == nil {
					t.Error("a damaged file was read")
				}
			}
		}
	}
}

func TestReadWAV(t *testing.T) {
	pcm := noisy(1000, 2)
	wav := WAV(pcm, 44100, 2)
	got, rate, ch, err := ReadWAV(wav)
	if err != nil || rate != 44100 || ch != 2 || !bytes.Equal(got, pcm) {
		t.Fatal(err, rate, ch)
	}
	list := append(append(append([]byte{}, wav[:36]...), "LIST\x03\x00\x00\x00abc\x00"...), wav[36:]...)
	if got, _, _, err := ReadWAV(list); err != nil || !bytes.Equal(got, pcm) {
		t.Error("with another chunk before the sound:", err)
	}
	// 24 bits: rounded, never over the edge.
	deep := WAV([]byte{0x80, 0x01, 0x00, 0x7f, 0x01, 0x00, 0xff, 0xff, 0x7f, 0x00, 0x00, 0x80, 0xff, 0xff, 0xff, 0x00, 0xfe, 0xff}, 48000, 2)
	deep[34] = 24
	if got, _, _, err := ReadWAV(deep); err != nil || !bytes.Equal(got, []byte{2, 0, 1, 0, 0xff, 0x7f, 0, 0x80, 0, 0, 0xfe, 0xff}) {
		t.Error("24 bits:", got, err)
	}
	for _, bad := range [][]byte{nil, []byte("RIFF"), wav[:30], append([]byte("OggS"), wav[4:]...)} {
		if _, _, _, err := ReadWAV(bad); err == nil {
			t.Error("not a WAV, but read")
		}
	}
}

func TestWaveform(t *testing.T) {
	loud := noisy(48000, 2)
	m := Waveform(loud, 2)
	if m.Bounds().Dx() != WaveWidth || m.RGBAAt(waveGap/2, WaveHeight/2) != waveInk || m.RGBAAt(0, WaveHeight/2) != waveBack {
		t.Error("no bars")
	}
	Waveform(loud[:4], 2) // shorter than the bars are many
}

func TestMono(t *testing.T) {
	for _, rate := range []int{16000, 24000, 44100, 48000} {
		var pcm []byte
		for i := range rate { // a second of 440 Hz, only at the left
			pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(16000*math.Sin(2*math.Pi*440*float64(i)/float64(rate)))))
			pcm = append(pcm, 0, 0)
		}
		m := Mono(pcm, rate, 2, 24000)
		if len(m) != 48000 {
			t.Fatal(rate, len(m))
		}
		worst := 0.0
		for i := 200; i < 23800; i++ {
			worst = max(worst, math.Abs(float64(int16(binary.LittleEndian.Uint16(m[i*2:])))-8000*math.Sin(2*math.Pi*440*float64(i)/24000)))
		}
		if worst > 20 {
			t.Errorf("%d Hz: off by %.0f", rate, worst)
		}
	}
}
