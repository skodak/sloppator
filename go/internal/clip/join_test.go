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
			back, rate, ch, err := decodeFLAC(f.StreamInfo, inTurn(f.Frames))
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
			if err := Join(&out, c.a, c.b, c.end, c.begin, Transition{}); err != nil {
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
			if err := Join(&twice, j, c.a, n-1, 2, Transition{}); err != nil || len(read(twice.Bytes()).Frames) != n-1+len(c.a.Frames)-1 {
				t.Errorf("again: %v", err)
			}
		})
	}
	// The pictures are those of the two files, to the bit.
	var out bytes.Buffer
	Join(&out, a, b, 47, 5, Transition{})
	size := 178 * 98 * 3 / 2
	want := append(append([]byte(nil), pictures(A)[:47*size]...), pictures(B)[4*size:]...)
	if got := pictures(out.Bytes()); !bytes.Equal(got, want) {
		t.Errorf("pictures: %d bytes, not %d, or others", len(got), len(want))
	}

	for _, no := range [][2]int{{0, 1}, {51, 1}, {1, 0}, {1, 41}} {
		if Join(&out, a, b, no[0], no[1], Transition{}) == nil {
			t.Errorf("%v", no)
		}
	}
	if Join(&out, a, &Clip{W: 64, H: 64, FPS: 24, Frames: a.Frames}, 1, 1, Transition{}) == nil {
		t.Error("another size")
	}
	for _, bad := range [][]byte{nil, []byte("hello"), A[:len(A)/2], A[:200]} {
		if _, err := Read(bad); err == nil {
			t.Error("a broken file was read")
		}
	}
}

// A transition takes the place of frames; what is before and after it stays to the bit, and the sound is as long as the picture.
func TestTransition(t *testing.T) {
	a, err := Read(film(t, 0, 50, tone(34000, 0.05)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Read(film(t, 100, 40, tone(27000, 0.02)))
	if err != nil {
		t.Fatal(err)
	}
	drawn := func(n int) (out [][]byte) {
		for i := range n {
			out = append(out, picture(178, 98, 300+i))
		}
		return out
	}
	level := func(pcm []byte, from, to int) (most int) {
		for i := from * 16000 / 24 * 4; i < to*16000/24*4; i += 2 {
			v := int(int16(binary.LittleEndian.Uint16(pcm[i:])))
			most = max(most, v, -v)
		}
		return most
	}
	for _, c := range []struct {
		over        bool
		n, end      int
		begin, left int // left: frames of a that stay
		total       int
	}{{true, 12, 48, 3, 36, 48 + 38 - 12}, {false, 12, 48, 3, 42, 48 + 38}, {true, 48, 50, 1, 0, 0}, {true, 38, 38, 3, 0, 38}, {false, 2, 50, 1, 49, 90}} {
		var out bytes.Buffer
		err := Join(&out, a, b, c.end, c.begin, Transition{Pictures: drawn(c.n), Over: c.over})
		if c.total == 0 {
			if err == nil {
				t.Errorf("%+v is too long", c)
			}
			continue
		}
		if err != nil {
			t.Fatal(c, err)
		}
		j, err := Read(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if len(j.Frames) != c.total || abs(len(j.Sound)/4-c.total*16000/24) > 1 {
			t.Fatalf("%+v: %d frames, %d samples", c, len(j.Frames), len(j.Sound)/4)
		}
		for i := 1; i < len(j.Frames); i++ {
			if idrID(j.Frames[i]) == idrID(j.Frames[i-1]) {
				t.Errorf("%+v: frames %d and %d have the same number", c, i, i+1)
			}
		}
		for i := range c.left {
			if !bytes.Equal(j.Frames[i], a.Frames[i]) {
				t.Fatalf("%+v: frame %d is new", c, i+1)
			}
		}
		if n := len(j.Frames) - 1; !c.over && !bytes.Equal(withIDR(j.Frames[n], 0), withIDR(b.Frames[39], 0)) {
			t.Errorf("%+v: the last frame is another", c)
		}
		if c.left > 0 && !bytes.Equal(j.Sound[:c.left*16000/24*4], a.Sound[:c.left*16000/24*4]) {
			t.Errorf("%+v: the sound before it is another", c)
		}
		if !c.over && c.n > 2 {
			if quiet := level(j.Sound, c.end, c.end+1); quiet > 9000/4 {
				t.Errorf("%+v: %d in the middle", c, quiet)
			}
		}
	}
	var out bytes.Buffer
	if Join(&out, a, b, 40, 5, Transition{Pictures: [][]byte{{1, 2, 3}, {4}}, Over: true}) == nil {
		t.Error("pictures of another size")
	}
}

// Pieces of a clip are its own frames and its own sound, but for the moment after a joint.
func TestCut(t *testing.T) {
	c, err := Read(film(t, 0, 50, tone(34000, 0.05)))
	if err != nil {
		t.Fatal(err)
	}
	for _, pieces := range [][]Piece{{{11, 30}}, {{1, 10}, {31, 50}}, {{1, 10}, {12, 12}, {14, 50}}, {{1, 25}, {26, 50}}, {{40, 50}, {1, 5}}} {
		var out bytes.Buffer
		if err := Cut(&out, c, pieces); err != nil {
			t.Fatal(err)
		}
		j, err := Read(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		n, samples := 0, 0
		for _, p := range pieces {
			for f := p.From; f <= p.To; f++ {
				if !bytes.Equal(withIDR(j.Frames[n], 0), withIDR(c.Frames[f-1], 0)) {
					t.Fatalf("%v: frame %d is not %d", pieces, n+1, f)
				}
				if n++; n > 1 && idrID(j.Frames[n-1]) == idrID(j.Frames[n-2]) {
					t.Errorf("%v: frames %d and %d have the same number", pieces, n-1, n)
				}
			}
			from, to := (p.From-1)*16000/24, p.To*16000/24
			skip := min(16000*blend/1000, to-from)
			if !bytes.Equal(j.Sound[(samples+skip)*4:(samples+to-from)*4], c.Sound[(from+skip)*4:to*4]) {
				t.Errorf("%v: another sound in %v", pieces, p)
			}
			samples += to - from
		}
		if n != len(j.Frames) || samples*4 != len(j.Sound) {
			t.Errorf("%v: %d frames, %d samples", pieces, len(j.Frames), len(j.Sound)/4)
		}
		if len(pieces) == 2 && pieces[1].From == 26 && !bytes.Equal(j.Sound, c.Sound[:len(j.Sound)]) {
			t.Error("a cut with nothing thrown out is heard")
		}
	}
	var out bytes.Buffer
	for _, no := range [][]Piece{nil, {{0, 5}}, {{5, 4}}, {{1, 51}}} {
		if Cut(&out, c, no) == nil {
			t.Errorf("%v", no)
		}
	}
	mute, _ := Read(film(t, 0, 20, nil))
	if err := Cut(&out, mute, []Piece{{2, 5}, {8, 9}}); err != nil {
		t.Error(err)
	}
}

func abs(n int) int { return max(n, -n) }

// A clip of LTX and one of MiniMax: the sound of the first one is brought to the rate of the other.
func TestJoinRates(t *testing.T) {
	var ltx []byte // stereo, the left channel rising, the right one falling
	for i := range 16000 * 30 / 24 {
		ltx = binary.LittleEndian.AppendUint16(ltx, uint16(int16(i)))
		ltx = binary.LittleEndian.AppendUint16(ltx, uint16(int16(-i)))
	}
	a := &Clip{Sound: ltx, Rate: 16000, Channels: 2}
	up := a.withSound(32000, 2)
	if len(up.Sound) != 2*len(ltx) || up.Rate != 32000 || a.Rate != 16000 {
		t.Fatalf("%d bytes, %d Hz", len(up.Sound), up.Rate)
	}
	for i := range 1000 {
		l, r := int16(binary.LittleEndian.Uint16(up.Sound[i*4:])), int16(binary.LittleEndian.Uint16(up.Sound[i*4+2:]))
		if int(l) != i/2 || int(r) != -(i/2) {
			t.Fatalf("sample %d: %d %d", i, l, r)
		}
	}
	mono := &Clip{Sound: []byte{1, 0, 3, 0}, Rate: 8000, Channels: 1}
	if got := mono.withSound(16000, 2).Sound; !bytes.Equal(got, []byte{1, 0, 1, 0, 2, 0, 2, 0, 3, 0, 3, 0, 3, 0, 3, 0}) {
		t.Errorf("mono: %v", got)
	}
	first, err := Read(film(t, 0, 30, ltx))
	if err != nil {
		t.Fatal(err)
	}
	second := *first
	second.Rate, second.Sound = 32000, up.Sound
	for _, c := range [][2]*Clip{{first, &second}, {&second, first}} {
		var out bytes.Buffer
		if err := Join(&out, c[0], c[1], 30, 1, Transition{}); err != nil {
			t.Fatal(err)
		}
		if j, err := Read(out.Bytes()); err != nil || j.Rate != 32000 || len(j.Frames) != 60 || len(j.Sound) != 60*32000/24*4 {
			t.Errorf("%+v %v", j.Rate, err)
		}
	}
}
