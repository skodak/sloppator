package clip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/abema/go-mp4"
)

// picture has smooth areas, hard edges, fine lines and noise.
func picture(w, h, n int) []byte {
	r := rand.New(rand.NewSource(int64(n)))
	p := make([]byte, w*h*3)
	for y := range h {
		for x := range w {
			c := p[(y*w+x)*3:]
			switch {
			case (x-w/2-n*3)*(x-w/2-n*3)+(y-h/2)*(y-h/2) < h*h/16:
				c[0], c[1], c[2] = 250, 40, 20
			case x < w/4 && y > h/2:
				c[0], c[1], c[2] = byte(r.Intn(256)), byte(r.Intn(256)), byte(r.Intn(256))
			case x > w*3/4 && (x+y+n)%7 < 2:
				c[0], c[1], c[2] = 255, 255, 255
			default:
				v := 128 + 100*math.Sin(float64(x+n)/40)*math.Cos(float64(y)/30)
				c[0], c[1], c[2] = byte(v), byte(x*255/w), byte(y*255/h)
			}
		}
	}
	return p
}

func annexB(nals ...[]byte) []byte {
	var out []byte
	for _, n := range nals {
		out = append(append(out, 0, 0, 0, 1), n...)
	}
	return out
}

func ffmpeg(t *testing.T, args ...string) []byte {
	t.Helper()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg to check with")
	}
	cmd := exec.Command(bin, append([]string{"-v", "warning", "-xerror"}, args...)...)
	var out, complaints bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &complaints
	if err := cmd.Run(); err != nil || complaints.Len() > 0 {
		t.Fatalf("ffmpeg: %v\n%s", err, complaints.String())
	}
	return out.Bytes()
}

func psnr(a, b []byte) float64 {
	sum := 0.0
	for i := range a {
		d := float64(a[i]) - float64(b[i])
		sum += d * d
	}
	return 10 * math.Log10(255*255*float64(len(a))/max(sum, 1))
}

// Any decoder must read what is written here: ffmpeg is one, where it is installed.
func TestH264(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct{ w, h int }{{16, 16}, {320, 176}, {178, 98}} {
		for _, qp := range []int{0, 4, 12, 22, 30, 37, 51} {
			t.Run(fmt.Sprintf("%dx%d qp %d", c.w, c.h, qp), func(t *testing.T) {
				e, err := NewH264(c.w, c.h, 24, qp)
				if err != nil {
					t.Fatal(err)
				}
				stream := annexB(e.SPS(), e.PPS())
				var in []byte
				for n := range 3 {
					rgb := picture(c.w, c.h, n)
					b, err := e.Frame(rgb, n)
					if err != nil {
						t.Fatal(err)
					}
					in, stream = append(in, rgb...), append(stream, annexB(b)...)
				}
				file := filepath.Join(dir, "x.h264")
				os.WriteFile(file, stream, 0o600)
				out := ffmpeg(t, "-i", file, "-vf", "scale=in_color_matrix=bt709:in_range=tv:flags=accurate_rnd+full_chroma_int", "-pix_fmt", "rgb24", "-f", "rawvideo", "-")
				if len(out) != len(in) {
					t.Fatalf("%d bytes back, not %d", len(out), len(in))
				}
				t.Logf("%.1f dB, %d bytes", psnr(in, out), len(stream))
			})
		}
	}
}

// The encoder predicts from its own idea of the picture. A decoder with the filter off must
// have the same to the bit, else errors would grow to the right and down.
func TestH264Exact(t *testing.T) {
	dir := t.TempDir()
	for _, qp := range []int{0, 7, 22, 33, 40, 51} {
		e, _ := NewH264(320, 176, 24, qp)
		f := e.encode(picture(320, 176, 1), 0)
		if got, least := psnr(f.src[0].p, f.rec[0].p), max(20, 58-0.8*float64(qp)); got < least {
			t.Errorf("qp %d: %.1f dB, less than %.1f", qp, got, least)
		} else {
			t.Logf("qp %d: %.1f dB", qp, got)
		}
		file := filepath.Join(dir, "x.h264")
		os.WriteFile(file, annexB(e.SPS(), e.PPS(), nal(0x65, f.bw)), 0o600)
		out := ffmpeg(t, "-skip_loop_filter", "all", "-i", file, "-pix_fmt", "yuv420p", "-f", "rawvideo", "-")
		var want []byte
		for _, p := range f.rec {
			want = append(want, p.p...)
		}
		if !bytes.Equal(out, want) {
			for i := range want {
				if out[i] != want[i] {
					t.Errorf("qp %d: other from byte %d on (x %d, y %d): %d, not %d", qp, i, i%320, i/320, out[i], want[i])
					break
				}
			}
		}
	}
}

// Colours come back as they were: the matrix, the range and the order of the planes.
func TestH264Colours(t *testing.T) {
	for _, c := range [][3]byte{{255, 255, 255}, {0, 0, 0}, {230, 20, 20}, {20, 200, 30}, {30, 40, 220}, {125, 255, 31}} {
		e, _ := NewH264(64, 64, 24, 10)
		b, _ := e.Frame(bytes.Repeat(c[:], 64*64), 0)
		file := filepath.Join(t.TempDir(), "x.h264")
		os.WriteFile(file, annexB(e.SPS(), e.PPS(), b), 0o600)
		out := ffmpeg(t, "-i", file, "-vf", "scale=in_color_matrix=bt709:in_range=tv:flags=accurate_rnd+full_chroma_int", "-pix_fmt", "rgb24", "-f", "rawvideo", "-")
		for i := range 3 {
			if d := int(out[i]) - int(c[i]); d < -3 || d > 3 {
				t.Errorf("%v came back as %v", c, out[:3])
				break
			}
		}
	}
}

func TestFLAC(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, c := range []struct {
		name           string
		rate, channels int
		n              int
		at             func(i, c int) float64
	}{
		{"music", 48000, 2, 100000, func(i, c int) float64 { return 9000*math.Sin(float64(i)/30) + 3000*math.Sin(float64(i)/7+float64(c)) }},
		{"noise", 44100, 2, 9000, func(i, c int) float64 { return float64(r.Intn(65536) - 32768) }},
		{"silence", 24000, 1, 5000, func(i, c int) float64 { return 0 }},
		{"square", 24000, 2, 8192, func(i, c int) float64 { return float64(65535*(i/50%2^c) - 32768) }},
		{"one", 24000, 1, 1, func(i, c int) float64 { return 5 }},
		{"many frames", 24000, 1, 4096*130 + 3, func(i, c int) float64 { return float64(r.Intn(20)) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			var pcm []byte
			for i := range c.n {
				for ch := range c.channels {
					pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(c.at(i, ch))))
				}
			}
			f, err := NewFLAC(pcm, c.rate, c.channels)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range f.Frames {
				if b[2]&15 == 0 {
					t.Fatal("a frame without its rate: QuickTime plays no sound")
				}
			}
			file := append([]byte("fLaC\x80\x00\x00\x22"), f.StreamInfo...)
			for _, b := range f.Frames {
				file = append(file, b...)
			}
			name := filepath.Join(t.TempDir(), "x.flac")
			os.WriteFile(name, file, 0o600)
			if out := ffmpeg(t, "-err_detect", "crccheck", "-i", name, "-f", "s16le", "-"); !bytes.Equal(out, pcm) {
				t.Errorf("%d bytes back of %d, or others", len(out), len(pcm))
			}
			t.Logf("%d of %d bytes", len(file), len(pcm))
		})
	}
}

// The file has all that went in, in its place, and nothing about its making.
func TestMP4(t *testing.T) {
	for _, c := range []struct {
		name          string
		frames, sound int // samples; 0 = no sound
	}{{"both", 50, 100000}, {"no sound", 30, 0}, {"long sound", 3, 200000}, {"short sound", 60, 100}, {"one", 1, 2000}} {
		t.Run(c.name, func(t *testing.T) {
			e, _ := NewH264(178, 98, 24, DefaultQP)
			var frames [][]byte
			for n := range c.frames {
				b, _ := e.Frame(picture(178, 98, n), n)
				frames = append(frames, b)
			}
			var pcm []byte
			var sound *FLAC
			for i := range c.sound * 2 {
				pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(8000*math.Sin(float64(i)/20))))
			}
			if c.sound > 0 {
				sound, _ = NewFLAC(pcm, 48000, 2)
			}
			var out bytes.Buffer
			if err := e.MP4(&out, frames, sound); err != nil {
				t.Fatal(err)
			}
			info, err := mp4.Probe(bytes.NewReader(out.Bytes()))
			if err != nil || !info.FastStart || info.Tracks[0].Duration != uint64(c.frames) {
				t.Fatalf("%+v %v", info, err)
			}
			file := filepath.Join(t.TempDir(), "x.mp4")
			os.WriteFile(file, out.Bytes(), 0o600)
			if c.sound > 0 {
				if back := ffmpeg(t, "-i", file, "-map", "0:a", "-f", "s16le", "-"); !bytes.Equal(back, pcm) {
					t.Errorf("sound: %d bytes back of %d, or others", len(back), len(pcm))
				}
			}
			stream := annexB(e.SPS(), e.PPS())
			for _, f := range frames {
				stream = append(stream, annexB(f)...)
			}
			raw := filepath.Join(t.TempDir(), "x.h264")
			os.WriteFile(raw, stream, 0o600)
			if a, b := ffmpeg(t, "-i", file, "-map", "0:v", "-f", "rawvideo", "-"), ffmpeg(t, "-i", raw, "-f", "rawvideo", "-"); !bytes.Equal(a, b) {
				t.Errorf("pictures: %d bytes, not %d, or others", len(a), len(b))
			}
		})
	}
}

func BenchmarkFrame(b *testing.B) {
	e, _ := NewH264(1280, 704, 24, DefaultQP)
	p := picture(1280, 704, 0)
	for b.Loop() {
		e.Frame(p, 0)
	}
}

// A film is the same file as its frames made one by one.
func TestFilm(t *testing.T) {
	f, err := NewFilm(64, 32, 24, 22)
	if err != nil {
		t.Fatal(err)
	}
	var frames [][]byte
	for n := range 40 {
		rgb := bytes.Repeat([]byte{byte(n * 5), byte(n), 9}, 64*32)
		f.Add(rgb)
		b, _ := f.e.Frame(rgb, n)
		frames = append(frames, b)
	}
	var a, b bytes.Buffer
	if err := errors.Join(f.WriteMP4(&a, nil), f.e.MP4(&b, frames, nil)); err != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error(err, a.Len(), b.Len())
	}
	f.Add([]byte{1})
	if f.WriteMP4(io.Discard, nil) == nil {
		t.Error("a frame of another size")
	}
}
