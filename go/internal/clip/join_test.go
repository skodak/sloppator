package clip

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func tone(samples int, step float64) (pcm []byte) {
	for i := range samples {
		pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(9000*math.Sin(float64(i)*step))))
		pcm = binary.LittleEndian.AppendUint16(pcm, uint16(int16(7000*math.Cos(float64(i)*step/3))))
	}
	return pcm
}

func film(t *testing.T, from, frames int, pcm []byte) []byte {
	t.Helper()
	f, err := NewFilm(178, 98, 24, DefaultQP)
	if err != nil {
		t.Fatal(err)
	}
	for n := range frames {
		f.Add(picture(178, 98, from+n))
	}
	var sound *FLAC
	if pcm != nil {
		if sound, err = NewFLAC(pcm, 16000, 2); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := f.WriteMP4(&out, sound); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestDecodeFLAC(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	noise, wide := make([]byte, 40000), make([]byte, 0, 40000)
	r.Read(noise)
	for i := range 10000 { // the two sides far apart, for the middle and the difference
		v := int16(32767)
		if i%3 == 0 {
			v = -32768
		}
		wide = binary.LittleEndian.AppendUint16(wide, uint16(v))
		wide = binary.LittleEndian.AppendUint16(wide, uint16(-v-1))
	}
	quiet := make([]byte, 40000)
	for name, pcm := range map[string][]byte{"tone": tone(20000, 0.05), "noise": noise, "wide": wide, "silence": quiet, "short": tone(3, 1), "one": tone(1, 1)} {
		for _, channels := range []int{1, 2} {
			f, err := NewFLAC(pcm, 16000, channels)
			if err != nil {
				t.Fatal(err)
			}
			back, rate, ch, err := decodeFLAC(f.StreamInfo, f.Frames)
			if err != nil || rate != 16000 || ch != channels || !bytes.Equal(back, pcm) {
				t.Errorf("%s, %d channels: %v, %d bytes of %d", name, channels, err, len(back), len(pcm))
			}
		}
	}
}

func TestIDR(t *testing.T) {
	e, _ := NewH264(178, 98, 24, DefaultQP)
	for n := range 6 {
		f, _ := e.Frame(picture(178, 98, n), n)
		if id := idrID(f); id != uint32(n&1) {
			t.Fatalf("frame %d has %d", n, id)
		}
		for id := range uint32(3) {
			g := withIDR(f, id)
			if idrID(g) != id || !bytes.Equal(withIDR(g, uint32(n&1)), f) {
				t.Errorf("frame %d with %d", n, id)
			}
		}
	}
}

func TestJoin(t *testing.T) {
	read := func(b []byte) *Clip {
		t.Helper()
		c, err := Read(b)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	pictures := func(b []byte) []byte {
		file := filepath.Join(t.TempDir(), "x.mp4")
		os.WriteFile(file, b, 0o600)
		return ffmpeg(t, "-i", file, "-map", "0:v", "-f", "rawvideo", "-")
	}
	A, B := film(t, 0, 50, tone(32000, 0.05)), film(t, 100, 40, tone(26000, 0.02))
	a, b, mute := read(A), read(B), read(film(t, 200, 30, nil))
	if a.W != 178 || a.H != 98 || a.FPS != 24 || len(a.Frames) != 50 || !bytes.Equal(a.Sound, tone(32000, 0.05)) || mute.Sound != nil {
		t.Fatalf("read %d x %d, %d frames, %d bytes of sound", a.W, a.H, len(a.Frames), len(a.Sound))
	}
	for _, c := range []struct {
		name       string
		a, b       *Clip
		end, begin int
	}{{"same number", a, b, 47, 5}, {"both second", a, b, 48, 4}, {"other number", a, b, 48, 5}, {"whole", a, b, 50, 1}, {"one each", a, b, 1, 40}, {"mute first", mute, a, 30, 1}, {"mute second", a, mute, 20, 3}} {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := Join(&out, c.a, c.b, c.end, c.begin); err != nil {
				t.Fatal(err)
			}
			j := read(out.Bytes())
			n := c.end + len(c.b.Frames) - c.begin + 1
			if len(j.Frames) != n || len(j.Sound) != (c.end*16000/24+len(c.b.Frames)*16000/24-(c.begin-1)*16000/24)*4 {
				t.Fatalf("%d frames, %d bytes of sound", len(j.Frames), len(j.Sound))
			}
			for i := 1; i < n; i++ {
				if idrID(j.Frames[i]) == idrID(j.Frames[i-1]) {
					t.Errorf("frames %d and %d have the same number", i, i+1)
				}
			}
			if cut := c.end * 16000 / 24 * 4; c.a.Sound != nil && !bytes.Equal(j.Sound[:min(cut, len(c.a.Sound))], c.a.Sound[:min(cut, len(c.a.Sound))]) {
				t.Error("the sound before the joint is another")
			}
			// Again with the result: rinse and repeat.
			var twice bytes.Buffer
			if err := Join(&twice, j, c.a, n-1, 2); err != nil || len(read(twice.Bytes()).Frames) != n-1+len(c.a.Frames)-1 {
				t.Errorf("again: %v", err)
			}
		})
	}
	// The pictures are those of the two files, to the bit.
	var out bytes.Buffer
	Join(&out, a, b, 47, 5)
	size := 178 * 98 * 3 / 2
	want := append(append([]byte(nil), pictures(A)[:47*size]...), pictures(B)[4*size:]...)
	if got := pictures(out.Bytes()); !bytes.Equal(got, want) {
		t.Errorf("pictures: %d bytes, not %d, or others", len(got), len(want))
	}

	for _, no := range [][2]int{{0, 1}, {51, 1}, {1, 0}, {1, 41}} {
		if Join(&out, a, b, no[0], no[1]) == nil {
			t.Errorf("%v", no)
		}
	}
	if Join(&out, a, &Clip{W: 64, H: 64, FPS: 24, Frames: a.Frames}, 1, 1) == nil {
		t.Error("another size")
	}
	for _, bad := range [][]byte{nil, []byte("hello"), A[:len(A)/2], A[:200]} {
		if _, err := Read(bad); err == nil {
			t.Error("a broken file was read")
		}
	}
}
