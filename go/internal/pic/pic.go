// Package pic reads image files the user brings: photos turned upright, with a limit
// on their size in memory.
package pic

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // decoders
	_ "image/jpeg"
	"image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// MaxPixels is the biggest image read: a small file can unpack to gigabytes.
const MaxPixels = 100_000_000

// ErrFormat is returned for a file that is no image of a known kind.
var ErrFormat = errors.New("that file is not an image this can read (PNG, JPEG, GIF or WebP)")

// Check reads only the header.
func Check(data []byte) error {
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || c.Width <= 0 || c.Height <= 0 {
		return ErrFormat
	}
	if c.Width > MaxPixels/c.Height {
		return fmt.Errorf("that image is too big: %d x %d pixels", c.Width, c.Height)
	}
	return nil
}

// Decode reads an image file, upright: phones store photos as the sensor
// lies and write beside them how to turn them.
func Decode(data []byte) (image.Image, error) {
	if err := Check(data); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrFormat
	}
	return upright(toSRGB(img, iccProfile(data)), orientation(data)), nil
}

// PNG turns an image file into a PNG with sides of at most maxSide.
func PNG(data []byte, maxSide int) ([]byte, error) {
	img, err := Decode(data)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if s := max(b.Dx(), b.Dy()); s > maxSide {
		dst := image.NewNRGBA(image.Rect(0, 0, max(1, b.Dx()*maxSide/s), max(1, b.Dy()*maxSide/s)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		img = dst
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// orientation is the EXIF orientation of a JPEG, 1 to 8; 1 (as it is) when there
// is none.
func orientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return 1
	}
	for p := 2; p+4 <= len(data) && data[p] == 0xff; {
		marker, n := data[p+1], int(binary.BigEndian.Uint16(data[p+2:]))
		if marker == 0xff { // filler
			p++
			continue
		}
		if marker == 0xda || n < 2 || p+2+n > len(data) { // the pixels begin
			return 1
		}
		if seg := data[p+4 : p+2+n]; marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		p += 2 + n
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if t[0] == 'I' {
		order = binary.LittleEndian
	}
	at := int64(order.Uint32(t[4:]))
	if at+2 > int64(len(t)) {
		return 1
	}
	for i, n := int64(0), int64(order.Uint16(t[at:])); i < n; i++ {
		e := at + 2 + 12*i
		if e+12 > int64(len(t)) {
			return 1
		}
		if order.Uint16(t[e:]) == 0x0112 {
			if o := int(order.Uint16(t[e+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 1
		}
	}
	return 1
}

// upright undoes an EXIF orientation.
func upright(src image.Image, o int) image.Image {
	if o <= 1 || o > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	in := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(in, in.Bounds(), src, b.Min, draw.Src)
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	out := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := range h {
		for x := range w {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(dx, dy):][:4], in.Pix[in.PixOffset(x, y):][:4])
		}
	}
	return out
}
