package store

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
)

func pngChunk(kind string, data []byte) []byte {
	c := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	c = append(c, kind...)
	c = append(c, data...)
	return binary.BigEndian.AppendUint32(c, crc32.ChecksumIEEE(append([]byte(kind), data...)))
}

func TestCleanPNG(t *testing.T) {
	var buf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.Pix[5] = 200
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	plain := buf.Bytes()
	// Metadata after IHDR (13 bytes of data, 25 with length, type and CRC).
	at := len(pngSignature) + 25
	dirty := append([]byte{}, plain[:at]...)
	dirty = append(dirty, pngChunk("tEXt", []byte("parameters\x00a raccoon chef, Seed: 7"))...)
	dirty = append(dirty, pngChunk("sRGB", []byte{0})...)
	dirty = append(dirty, pngChunk("eXIf", []byte("MM\x00*"))...)
	dirty = append(dirty, pngChunk("coMf", []byte(`{"workflow":1}`))...)
	dirty = append(dirty, plain[at:]...)
	dirty = append(dirty, "trailing junk"...)

	got, err := CleanPNG(dirty)
	if err != nil {
		t.Fatal(err)
	}
	want := append(append(append([]byte{}, plain[:at]...), pngChunk("sRGB", []byte{0})...), plain[at:]...)
	if !bytes.Equal(got, want) {
		t.Errorf("cleaned:\n%q\nwant\n%q", got, want)
	}
	for _, s := range []string{"raccoon", "eXIf", "workflow", "junk"} {
		if bytes.Contains(got, []byte(s)) {
			t.Errorf("%s kept", s)
		}
	}
	if same, _ := CleanPNG(plain); !bytes.Equal(same, plain) {
		t.Error("a clean PNG changed")
	}
	for _, bad := range [][]byte{nil, []byte("GIF89a"), plain[:at+5], dirty[:len(dirty)-30]} {
		if _, err := CleanPNG(bad); err == nil {
			t.Errorf("%d bytes taken", len(bad))
		}
	}
}
