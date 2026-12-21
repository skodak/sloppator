package pic

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/draw"
	"io"
	"math"
)

// Colours. Photos of newer phones and cameras are in wider spaces than sRGB
// (Display P3, Adobe RGB), said by an ICC profile in the file. Go's decoders
// ignore it, and the profile goes with the metadata, so the colours would look
// dull. Images are turned into sRGB instead, which is what models and browsers
// assume. Only profiles of three primaries and curves are read, which those
// spaces are; another kind leaves the pixels as they are.

// iccProfile finds the ICC profile of a JPEG, PNG or WebP file; nil if none.
func iccProfile(data []byte) []byte {
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xd8}):
		return jpegICC(data)
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return pngICC(data)
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return webpICC(data)
	}
	return nil
}

// jpegICC joins the APP2 parts of a profile, in the order of their numbers.
func jpegICC(data []byte) []byte {
	parts := map[byte][]byte{}
	count := 0
	for p := 2; p+4 <= len(data) && data[p] == 0xff; {
		marker, n := data[p+1], int(binary.BigEndian.Uint16(data[p+2:]))
		if marker == 0xff {
			p++
			continue
		}
		if marker == 0xda || n < 2 || p+2+n > len(data) {
			break
		}
		if seg := data[p+4 : p+2+n]; marker == 0xe2 && len(seg) > 14 && bytes.HasPrefix(seg, []byte("ICC_PROFILE\x00")) {
			parts[seg[12]] = seg[14:]
			count = int(seg[13])
		}
		p += 2 + n
	}
	if count == 0 || len(parts) != count {
		return nil
	}
	var out []byte
	for i := 1; i <= count; i++ {
		part, ok := parts[byte(i)]
		if !ok {
			return nil
		}
		out = append(out, part...)
	}
	return out
}

func pngICC(data []byte) []byte {
	for rest := data[8:]; len(rest) >= 12; {
		n := binary.BigEndian.Uint32(rest)
		if uint64(n) > uint64(len(rest)-12) {
			return nil
		}
		kind, body := string(rest[4:8]), rest[8:8+n]
		switch kind {
		case "iCCP":
			// A name, a zero, the method (0, zlib), the compressed profile.
			z := bytes.IndexByte(body, 0)
			if z < 0 || z+2 > len(body) || body[z+1] != 0 {
				return nil
			}
			r, err := zlib.NewReader(bytes.NewReader(body[z+2:]))
			if err != nil {
				return nil
			}
			p, err := io.ReadAll(io.LimitReader(r, 4<<20))
			if err != nil {
				return nil
			}
			return p
		case "IDAT", "IEND":
			return nil
		}
		rest = rest[12+n:]
	}
	return nil
}

func webpICC(data []byte) []byte {
	for rest := data[12:]; len(rest) >= 8; {
		n := uint64(binary.LittleEndian.Uint32(rest[4:]))
		if n > uint64(len(rest)-8) {
			return nil
		}
		if string(rest[:4]) == "ICCP" {
			return rest[8 : 8+n]
		}
		rest = rest[8+n+n%2:]
	}
	return nil
}

// curve maps 0..1 to linear light.
type curve func(float64) float64

// matrixProfile is an RGB profile: the XYZ (D50) of its primaries and a curve each.
type matrixProfile struct {
	m      [3][3]float64 // XYZ = m · linear RGB
	curves [3]curve
}

func s15(b []byte) float64 { return float64(int32(binary.BigEndian.Uint32(b))) / 65536 }

// parseICC reads a profile of primaries and curves; ok is false for anything else.
func parseICC(p []byte) (prof matrixProfile, ok bool) {
	if len(p) < 132 || string(p[16:20]) != "RGB " || string(p[20:24]) != "XYZ " {
		return prof, false
	}
	tags := map[string][]byte{}
	n := int(binary.BigEndian.Uint32(p[128:]))
	for i := range min(n, 100) {
		e := 132 + 12*i
		if e+12 > len(p) {
			return prof, false
		}
		at, size := uint64(binary.BigEndian.Uint32(p[e+4:])), uint64(binary.BigEndian.Uint32(p[e+8:]))
		if at+size > uint64(len(p)) {
			return prof, false
		}
		tags[string(p[e:e+4])] = p[at : at+size]
	}
	for i, sig := range []string{"rXYZ", "gXYZ", "bXYZ"} {
		t := tags[sig]
		if len(t) < 20 || string(t[:4]) != "XYZ " {
			return prof, false
		}
		for row := range 3 {
			prof.m[row][i] = s15(t[8+4*row:])
		}
	}
	for i, sig := range []string{"rTRC", "gTRC", "bTRC"} {
		c := parseCurve(tags[sig])
		if c == nil {
			return prof, false
		}
		prof.curves[i] = c
	}
	return prof, true
}

func parseCurve(t []byte) curve {
	if len(t) < 12 {
		return nil
	}
	switch string(t[:4]) {
	case "curv":
		n := int(binary.BigEndian.Uint32(t[8:]))
		if len(t) < 12+2*n {
			return nil
		}
		switch n {
		case 0:
			return func(x float64) float64 { return x }
		case 1:
			g := float64(binary.BigEndian.Uint16(t[12:])) / 256
			return func(x float64) float64 { return math.Pow(x, g) }
		}
		table := make([]float64, n)
		for i := range table {
			table[i] = float64(binary.BigEndian.Uint16(t[12+2*i:])) / 65535
		}
		return func(x float64) float64 {
			f := x * float64(n-1)
			i := min(int(f), n-2)
			return table[i] + (table[i+1]-table[i])*(f-float64(i))
		}
	case "para":
		counts := []int{1, 3, 4, 5, 7}
		kind := int(binary.BigEndian.Uint16(t[8:]))
		if kind >= len(counts) || len(t) < 12+4*counts[kind] {
			return nil
		}
		var v [7]float64 // g a b c d e f
		v[1] = 1
		for i := range counts[kind] {
			v[i] = s15(t[12+4*i:])
		}
		g, a, b, c, d, e, f := v[0], v[1], v[2], v[3], v[4], v[5], v[6]
		pow := func(x float64) float64 { return math.Pow(max(a*x+b, 0), g) }
		switch kind {
		case 0:
			return func(x float64) float64 { return math.Pow(x, g) }
		case 1:
			return pow
		case 2:
			return func(x float64) float64 { return pow(x) + c }
		case 3:
			return func(x float64) float64 {
				if x >= d {
					return pow(x)
				}
				return c * x
			}
		default:
			return func(x float64) float64 {
				if x >= d {
					return pow(x) + e
				}
				return c*x + f
			}
		}
	}
	return nil
}

// srgbD50 is sRGB's matrix as ICC profiles have it (adapted to D50).
var srgbD50 = [3][3]float64{
	{0.4360747, 0.3850649, 0.1430804},
	{0.2225045, 0.7168786, 0.0606169},
	{0.0139322, 0.0971045, 0.7141733},
}

func srgbLinear(x float64) float64 {
	if x <= 0.04045 {
		return x / 12.92
	}
	return math.Pow((x+0.055)/1.055, 2.4)
}

func srgbEncode(x float64) float64 {
	if x <= 0.0031308 {
		return 12.92 * x
	}
	return 1.055*math.Pow(x, 1/2.4) - 0.055
}

func invert(m [3][3]float64) [3][3]float64 {
	a, b, c := m[0][0], m[0][1], m[0][2]
	d, e, f := m[1][0], m[1][1], m[1][2]
	g, h, i := m[2][0], m[2][1], m[2][2]
	det := a*(e*i-f*h) - b*(d*i-f*g) + c*(d*h-e*g)
	return [3][3]float64{
		{(e*i - f*h) / det, (c*h - b*i) / det, (b*f - c*e) / det},
		{(f*g - d*i) / det, (a*i - c*g) / det, (c*d - a*f) / det},
		{(d*h - e*g) / det, (b*g - a*h) / det, (a*e - b*d) / det},
	}
}

// isSRGB: a profile that is sRGB already, within what 8 bits show.
func (p matrixProfile) isSRGB() bool {
	for r := range 3 {
		for c := range 3 {
			if math.Abs(p.m[r][c]-srgbD50[r][c]) > 0.002 {
				return false
			}
		}
	}
	for _, cv := range p.curves {
		for v := range 256 {
			if x := float64(v) / 255; math.Abs(cv(x)-srgbLinear(x)) > 0.002 {
				return false
			}
		}
	}
	return true
}

// toSRGB turns an image with the ICC profile icc into sRGB. Colours sRGB does
// not have are cut to its nearest edge. Without a profile it does nothing.
func toSRGB(img image.Image, icc []byte) image.Image {
	prof, ok := parseICC(icc)
	if !ok || prof.isSRGB() {
		return img
	}
	inv := invert(srgbD50)
	var m [3][3]float64 // linear sRGB = inv · prof.m · linear RGB
	for r := range 3 {
		for c := range 3 {
			for k := range 3 {
				m[r][c] += inv[r][k] * prof.m[k][c]
			}
		}
	}
	var lin [3][256]float64
	for ch := range 3 {
		for v := range 256 {
			lin[ch][v] = prof.curves[ch](float64(v) / 255)
		}
	}
	const steps = 4096
	var enc [steps + 1]uint8
	for i := range enc {
		enc[i] = uint8(math.Round(255 * srgbEncode(float64(i)/steps)))
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	for i := 0; i+3 < len(out.Pix); i += 4 {
		px := out.Pix[i : i+3 : i+3]
		r, g, bl := lin[0][px[0]], lin[1][px[1]], lin[2][px[2]]
		for ch := range 3 {
			v := m[ch][0]*r + m[ch][1]*g + m[ch][2]*bl
			px[ch] = enc[int(math.Round(min(max(v, 0), 1)*steps))]
		}
	}
	return out
}
