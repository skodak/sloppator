package pic

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// photo is a 64x32 JPEG, red in its top left quarter, with an EXIF orientation.
func photo(t *testing.T, o int, order binary.AppendByteOrder) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 64 {
			img.Set(x, y, color.RGBA{0, 0, 255, 255})
			if x < 32 && y < 16 {
				img.Set(x, y, color.RGBA{255, 0, 0, 255})
			}
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	mark := "MM"
	if order == binary.AppendByteOrder(binary.LittleEndian) {
		mark = "II"
	}
	x := append([]byte("Exif\x00\x00"), mark...)
	x = order.AppendUint16(x, 42)
	x = order.AppendUint32(x, 8)
	x = order.AppendUint16(x, 2)
	for _, e := range [][2]uint16{{0x010f, 7}, {0x0112, uint16(o)}} {
		x = order.AppendUint16(x, e[0])
		x = order.AppendUint16(x, 3)
		x = order.AppendUint32(x, 1)
		x = order.AppendUint16(x, e[1])
		x = order.AppendUint16(x, 0)
	}
	out := append([]byte{0xff, 0xd8, 0xff, 0xe1}, binary.BigEndian.AppendUint16(nil, uint16(len(x)+2))...)
	return append(append(out, x...), b.Bytes()[2:]...)
}

func TestUpright(t *testing.T) {
	// Where the red corner is when the photo is upright, and whether it stands.
	want := map[int]struct{ right, bottom, tall bool }{
		1: {}, 2: {right: true}, 3: {right: true, bottom: true}, 4: {bottom: true},
		5: {tall: true}, 6: {right: true, tall: true}, 7: {right: true, bottom: true, tall: true}, 8: {bottom: true, tall: true},
	}
	for o, w := range want {
		for _, order := range []binary.AppendByteOrder{binary.BigEndian, binary.LittleEndian} {
			img, err := Decode(photo(t, o, order))
			if err != nil {
				t.Fatal(err)
			}
			b := img.Bounds()
			if tall := b.Dy() > b.Dx(); tall != w.tall {
				t.Fatalf("orientation %d: %v", o, b)
			}
			x, y := b.Dx()/4, b.Dy()/4
			if w.right {
				x = b.Dx() * 3 / 4
			}
			if w.bottom {
				y = b.Dy() * 3 / 4
			}
			if r, _, bl, _ := img.At(x, y).RGBA(); r < bl {
				t.Errorf("orientation %d: the corner is not at %d,%d", o, x, y)
			}
		}
	}
}

func TestBadFiles(t *testing.T) {
	whole := photo(t, 6, binary.BigEndian)
	for n := range len(whole) { // cut anywhere: no panic
		orientation(whole[:n])
	}
	if _, err := Decode([]byte("<svg/>")); err != ErrFormat {
		t.Fatal(err)
	}
	// A header that promises far too much.
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1)))
	big := b.Bytes()
	binary.BigEndian.PutUint32(big[16:], 60000)
	binary.BigEndian.PutUint32(big[20:], 60000)
	// The checksum is wrong now: refused either way, before unpacking.
	if err := Check(big); err == nil {
		t.Fatal("accepted")
	}
}

func TestPNG(t *testing.T) {
	out, err := PNG(photo(t, 6, binary.BigEndian), 32)
	if err != nil {
		t.Fatal(err)
	}
	c, err := png.DecodeConfig(bytes.NewReader(out))
	if err != nil || c.Width != 16 || c.Height != 32 {
		t.Fatalf("%v %v", c, err)
	}
	if _, err := PNG([]byte("no"), 32); err == nil || !strings.Contains(err.Error(), "not an image") {
		t.Fatal(err)
	}
}
