package clip

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// The decoder has what the encoder had to the bit, and after the filter what ffmpeg has.
func TestDecode(t *testing.T) {
	for _, size := range [][2]int{{320, 176}, {178, 98}, {16, 16}} {
		for qp := range 52 {
			e, err := NewH264(size[0], size[1], 24, qp)
			if err != nil {
				t.Fatal(err)
			}
			name := fmt.Sprintf("%v qp %d", size, qp)
			made := e.encode(picture(size[0], size[1], qp), 1)
			b := nal(0x65, made.bw)
			f, err := e.decode(b)
			if err != nil {
				t.Fatal(name, err)
			}
			made.deblock()
			for i := range 3 {
				if !bytes.Equal(made.rec[i].p, f.rec[i].p) {
					t.Fatal(name, "another picture than the encoder has, plane", i)
				}
			}
			if qp%4 != 2 && qp < 48 {
				continue
			}
			file := filepath.Join(t.TempDir(), "x.h264")
			os.WriteFile(file, annexB(e.SPS(), e.PPS(), b), 0o600)
			var got []byte
			for i, p := range f.rec {
				w, h := e.w, e.h
				if i > 0 {
					w, h = w/2, h/2
				}
				for y := range h {
					got = append(got, p.p[y*p.stride:y*p.stride+w]...)
				}
			}
			if out := ffmpeg(t, "-i", file, "-pix_fmt", "yuv420p", "-f", "rawvideo", "-"); !bytes.Equal(out, got) {
				t.Error(name, "another picture than ffmpeg has")
			}
		}
	}
}

func TestPicture(t *testing.T) {
	c, err := Read(film(t, 0, 3, nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Picture(0); err == nil {
		t.Error("frame 0")
	}
	if _, err := c.Picture(4); err == nil {
		t.Error("frame 4 of 3")
	}
	for _, colour := range [][3]byte{{255, 255, 255}, {0, 0, 0}, {230, 20, 20}, {20, 200, 30}, {30, 40, 220}, {125, 255, 31}} {
		e, _ := NewH264(66, 50, 24, DefaultQP)
		b, _ := e.Frame(bytes.Repeat(colour[:], 66*50), 0)
		c := &Clip{W: 66, H: 50, FPS: 24, Frames: [][]byte{b}}
		m, err := c.Picture(1)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 3 {
			if abs(int(m.Pix[i])-int(colour[i])) > 4 {
				t.Errorf("%v came back as %v", colour, m.Pix[:3])
				break
			}
		}
	}
	e, _ := NewH264(320, 176, 24, DefaultQP)
	in := picture(320, 176, 1)
	b, _ := e.Frame(in, 0)
	c = &Clip{W: 320, H: 176, FPS: 24, Frames: [][]byte{b}}
	m, _ := c.Picture(1)
	var out []byte
	for i := 0; i < len(m.Pix); i += 4 {
		out = append(out, m.Pix[i:i+3]...)
	}
	if db := psnr(in, out); db < 19 {
		t.Errorf("%.1f dB", db)
	} else {
		t.Logf("%.1f dB", db)
	}

	// Damage is an error or another picture, never a crash.
	r := rand.New(rand.NewSource(1))
	for range 300 {
		bad := bytes.Clone(b)
		for range 1 + r.Intn(4) {
			bad[1+r.Intn(len(bad)-1)] = byte(r.Intn(256))
		}
		e.decode(bad[:1+r.Intn(len(bad))])
		e.decode(bad)
	}
}

func TestWAV(t *testing.T) {
	pcm := tone(1000, 0.1)
	file := filepath.Join(t.TempDir(), "x.wav")
	os.WriteFile(file, WAV(pcm, 16000, 2), 0o600)
	if out := ffmpeg(t, "-guess_layout_max", "0", "-i", file, "-f", "s16le", "-"); !bytes.Equal(out, pcm) {
		t.Errorf("%d bytes back of %d, or others", len(out), len(pcm))
	}
}

func BenchmarkPicture(b *testing.B) {
	e, _ := NewH264(1280, 704, 24, DefaultQP)
	n, _ := e.Frame(picture(1280, 704, 0), 0)
	c := &Clip{W: 1280, H: 704, FPS: 24, Frames: [][]byte{n}}
	for b.Loop() {
		c.Picture(1)
	}
}
