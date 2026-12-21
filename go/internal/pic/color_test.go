package pic

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

func fixed(v float64) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(int32(math.Round(v*65536))))
}

// iccOf makes a profile of primaries (XYZ columns) and one curve tag for all three.
func iccOf(m [3][3]float64, trc []byte) []byte {
	type tag struct {
		sig  string
		body []byte
	}
	var tags []tag
	for i, sig := range []string{"rXYZ", "gXYZ", "bXYZ"} {
		b := []byte("XYZ \x00\x00\x00\x00")
		for row := range 3 {
			b = append(b, fixed(m[row][i])...)
		}
		tags = append(tags, tag{sig, b})
	}
	for _, sig := range []string{"rTRC", "gTRC", "bTRC"} {
		tags = append(tags, tag{sig, trc})
	}
	head := make([]byte, 128)
	copy(head[16:], "RGB XYZ ")
	table := binary.BigEndian.AppendUint32(nil, uint32(len(tags)))
	at := 128 + 4 + 12*len(tags)
	var data []byte
	for _, t := range tags {
		table = append(table, t.sig...)
		table = binary.BigEndian.AppendUint32(table, uint32(at+len(data)))
		table = binary.BigEndian.AppendUint32(table, uint32(len(t.body)))
		data = append(data, t.body...)
	}
	p := append(append(head, table...), data...)
	binary.BigEndian.PutUint32(p, uint32(len(p)))
	return p
}

func para(kind uint16, v ...float64) []byte {
	b := binary.BigEndian.AppendUint16([]byte("para\x00\x00\x00\x00"), kind)
	b = append(b, 0, 0)
	for _, x := range v {
		b = append(b, fixed(x)...)
	}
	return b
}

var (
	srgbCurve = para(3, 2.4, 1/1.055, 0.055/1.055, 1/12.92, 0.04045)
	linear    = []byte("curv\x00\x00\x00\x00\x00\x00\x00\x00")
	displayP3 = [3][3]float64{{0.515102, 0.291965, 0.157153}, {0.241196, 0.692245, 0.066561}, {-0.00105, 0.041881, 0.784378}}
)

func flat(c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

func near(t *testing.T, what string, img image.Image, want color.NRGBA, tol int) {
	t.Helper()
	got := color.NRGBAModel.Convert(img.At(img.Bounds().Min.X+3, img.Bounds().Min.Y+3)).(color.NRGBA)
	d := func(a, b uint8) bool { return int(a)-int(b) > tol || int(b)-int(a) > tol }
	if d(got.R, want.R) || d(got.G, want.G) || d(got.B, want.B) || got.A != want.A {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

func TestToSRGB(t *testing.T) {
	in := flat(color.NRGBA{200, 120, 80, 255})
	if out := toSRGB(in, iccOf(srgbD50, srgbCurve)); out != image.Image(in) {
		t.Error("an sRGB profile changed the pixels")
	}
	if out := toSRGB(in, []byte("rubbish")); out != image.Image(in) {
		t.Error("a broken profile changed the pixels")
	}
	near(t, "linear", toSRGB(flat(color.NRGBA{128, 128, 128, 255}), iccOf(srgbD50, linear)), color.NRGBA{188, 188, 188, 255}, 1)
	swapped := srgbD50
	for row := range 3 {
		swapped[row][0], swapped[row][1] = srgbD50[row][1], srgbD50[row][0]
	}
	near(t, "swapped primaries", toSRGB(flat(color.NRGBA{255, 0, 0, 128}), iccOf(swapped, srgbCurve)), color.NRGBA{0, 255, 0, 128}, 1)
	p3 := iccOf(displayP3, srgbCurve)
	near(t, "P3 colour", toSRGB(in, p3), color.NRGBA{213, 115, 70, 255}, 1)
	near(t, "P3 grey", toSRGB(flat(color.NRGBA{128, 128, 128, 255}), p3), color.NRGBA{128, 128, 128, 255}, 1)
	near(t, "P3 red, cut", toSRGB(flat(color.NRGBA{255, 0, 0, 255}), p3), color.NRGBA{255, 0, 0, 255}, 1)
	// A table curve the same as a gamma: 2.2.
	table := binary.BigEndian.AppendUint32([]byte("curv\x00\x00\x00\x00"), 1024)
	for i := range 1024 {
		table = binary.BigEndian.AppendUint16(table, uint16(math.Round(65535*math.Pow(float64(i)/1023, 2.2))))
	}
	gamma := append([]byte("curv\x00\x00\x00\x00\x00\x00\x00\x01"), 2, 0x33)
	a, b := toSRGB(in, iccOf(displayP3, table)), toSRGB(in, iccOf(displayP3, gamma))
	near(t, "table as gamma", a, color.NRGBAModel.Convert(b.At(3, 3)).(color.NRGBA), 1)
}

// The profile is found in the files: JPEG in two parts, PNG and WebP.
func TestICCInFiles(t *testing.T) {
	p3 := iccOf(displayP3, srgbCurve)
	var j bytes.Buffer
	jpeg.Encode(&j, flat(color.NRGBA{200, 120, 80, 255}), &jpeg.Options{Quality: 100})
	half := len(p3) / 2
	seg := func(i int, part []byte) []byte {
		s := append([]byte("ICC_PROFILE\x00"), byte(i), 2)
		s = append(s, part...)
		return append([]byte{0xff, 0xe2}, append(binary.BigEndian.AppendUint16(nil, uint16(len(s)+2)), s...)...)
	}
	jp := append([]byte{0xff, 0xd8}, seg(2, p3[half:])...)
	jp = append(append(jp, seg(1, p3[:half])...), j.Bytes()[2:]...)
	if got := iccProfile(jp); !bytes.Equal(got, p3) {
		t.Fatalf("JPEG profile: %d bytes", len(got))
	}
	img, err := Decode(jp)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "P3 JPEG", img, color.NRGBA{213, 115, 70, 255}, 3)

	var pn bytes.Buffer
	png.Encode(&pn, flat(color.NRGBA{200, 120, 80, 255}))
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(p3)
	w.Close()
	body := append([]byte("Display P3\x00\x00"), z.Bytes()...)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	chunk = append(append(chunk, "iCCP"...), body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(append([]byte("iCCP"), body...)))
	at := 8 + 25
	pp := append(append(append([]byte{}, pn.Bytes()[:at]...), chunk...), pn.Bytes()[at:]...)
	img, err = Decode(pp)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "P3 PNG", img, color.NRGBA{213, 115, 70, 255}, 1)

	wp := []byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x20\x00\x00\x00\x07\x00\x00\x07\x00\x00ICCP")
	wp = binary.LittleEndian.AppendUint32(wp, uint32(len(p3)))
	wp = append(wp, p3...)
	if got := webpICC(wp); !bytes.Equal(got, p3) {
		t.Errorf("WebP profile: %d bytes", len(got))
	}
	// No profile, no change.
	if iccProfile(pn.Bytes()) != nil || iccProfile(j.Bytes()) != nil {
		t.Error("a profile in a file without one")
	}
}
