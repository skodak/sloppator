package store

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// pngKeep are the chunks a picture needs to look the same: the image itself,
// its transparency and its colours. Everything else (text, EXIF, time, the
// private chunks of other programs) is metadata, and goes.
var pngKeep = map[string]bool{
	"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true,
	"tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true, "iCCP": true, "cICP": true, "sBIT": true,
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// CleanPNG returns the PNG without its metadata, for saving and for sending. The kept
// chunks are untouched: no decoding, the same pixels byte for byte.
func CleanPNG(data []byte) ([]byte, error) {
	bad := errors.New("not a PNG image")
	if !bytes.HasPrefix(data, pngSignature) {
		return nil, bad
	}
	out := make([]byte, 0, len(data))
	out = append(out, pngSignature...)
	for rest := data[len(pngSignature):]; ; {
		if len(rest) < 12 {
			return nil, bad
		}
		n := binary.BigEndian.Uint32(rest)
		if uint64(n) > uint64(len(rest)-12) {
			return nil, bad
		}
		chunk, kind := rest[:12+n], string(rest[4:8])
		if pngKeep[kind] {
			out = append(out, chunk...)
		}
		rest = rest[12+n:]
		if kind == "IEND" {
			return out, nil
		}
	}
}
