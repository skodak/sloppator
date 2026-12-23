package clip

import (
	"encoding/binary"
	"errors"
	"io"

	"github.com/abema/go-mp4"
)

// MP4 writes the frames of e, in their order, with their sound (nil = none) as a file that
// plays while it still loads. It says nothing about when, how or by what it was made.
func (e *H264) MP4(w io.Writer, frames [][]byte, sound *FLAC) error {
	if len(frames) == 0 {
		return errors.New("clip: no pictures")
	}
	const second = 1000 // the unit of time of the whole file
	ms := func(n, rate int) uint32 { return uint32((int64(n)*second + int64(rate) - 1) / int64(rate)) }
	video := &track{kind: "vide", id: 1, rate: uint32(e.fps), each: 1, count: len(frames), length: ms(len(frames), e.fps)}
	for _, f := range frames {
		video.sizes = append(video.sizes, uint32(len(f)+4))
	}
	tracks := []*track{video}
	if sound != nil {
		t := &track{kind: "soun", id: 2, rate: uint32(sound.Rate), each: FLACBlock, count: sound.Samples, length: ms(sound.Samples, sound.Rate)}
		for _, f := range sound.Frames {
			t.sizes = append(t.sizes, uint32(len(f)))
		}
		tracks = append(tracks, t)
	}

	// The data: about a second of pictures, then of sound, and so on.
	total := uint64(0)
	for sec := 1; ; sec++ {
		more := false
		for _, t := range tracks {
			until := min(len(t.sizes), (sec*int(t.rate)+int(t.each)-1)/int(t.each))
			if until > t.done {
				t.chunks = append(t.chunks, chunk{t.done, until, total})
				for _, s := range t.sizes[t.done:until] {
					total += uint64(s)
				}
				t.done = until
			}
			more = more || t.done < len(t.sizes)
		}
		if !more {
			break
		}
	}
	if total > 1<<32-1<<24 {
		return errors.New("clip: too long for one file")
	}

	// The head comes first and has the places of the data in it: its size does not depend on them.
	head, err := e.head(tracks, sound, 0)
	if err == nil {
		head, err = e.head(tracks, sound, uint32(len(head)+8))
	}
	if err != nil {
		return err
	}
	head = binary.BigEndian.AppendUint32(head, uint32(total+8))
	head = append(head, "mdat"...)
	if _, err := w.Write(head); err != nil {
		return err
	}
	for i := 0; i < len(video.chunks) || sound != nil && i < len(tracks[1].chunks); i++ {
		if i < len(video.chunks) {
			for _, f := range video.chunks[i].in(frames) {
				if err := writeAll(w, [][]byte{binary.BigEndian.AppendUint32(nil, uint32(len(f))), f}); err != nil {
					return err
				}
			}
		}
		if sound != nil && i < len(tracks[1].chunks) {
			if err := writeAll(w, tracks[1].chunks[i].in(sound.Frames)); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeAll(w io.Writer, parts [][]byte) error {
	for _, p := range parts {
		if _, err := w.Write(p); err != nil {
			return err
		}
	}
	return nil
}

// track is the picture or the sound. Its time runs with rate units in a second; a frame takes
// each of them, all together count.
type track struct {
	kind       string
	id         uint32
	rate, each uint32
	count      int
	length     uint32 // in the time of the file
	sizes      []uint32
	chunks     []chunk
	done       int
}

type chunk struct {
	from, to int
	at       uint64 // in the data
}

func (c chunk) in(frames [][]byte) [][]byte { return frames[c.from:c.to] }

// memory is a file for the boxes, whose sizes are written last.
type memory struct {
	b  []byte
	at int
}

func (m *memory) Write(p []byte) (int, error) {
	n := copy(m.b[m.at:], p)
	m.b = append(m.b, p[n:]...)
	m.at += len(p)
	return len(p), nil
}

func (m *memory) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		m.at = int(offset)
	case io.SeekCurrent:
		m.at += int(offset)
	default:
		m.at = len(m.b) + int(offset)
	}
	if m.at < 0 || m.at > len(m.b) {
		return 0, errors.New("clip: a seek outside the file")
	}
	return int64(m.at), nil
}

// boxes writes a tree of them; the first error stays.
type boxes struct {
	w   *mp4.Writer
	err error
}

func (b *boxes) box(p mp4.IImmutableBox, children ...func()) {
	if b.err != nil {
		return
	}
	if _, b.err = b.w.StartBox(&mp4.BoxInfo{Type: p.GetType()}); b.err != nil {
		return
	}
	if _, b.err = mp4.Marshal(b.w, p, mp4.Context{}); b.err != nil {
		return
	}
	for _, c := range children {
		c()
	}
	if b.err == nil {
		_, b.err = b.w.EndBox()
	}
}

var upright = [9]int32{1 << 16, 0, 0, 0, 1 << 16, 0, 0, 0, 1 << 30}

// head is all before the data, which begins at data in the file.
func (e *H264) head(tracks []*track, sound *FLAC, data uint32) ([]byte, error) {
	m := &memory{}
	b := &boxes{w: mp4.NewWriter(m)}
	b.box(&mp4.Ftyp{MajorBrand: [4]byte{'i', 's', 'o', 'm'}, MinorVersion: 512, CompatibleBrands: []mp4.CompatibleBrandElem{
		{CompatibleBrand: [4]byte{'i', 's', 'o', 'm'}}, {CompatibleBrand: [4]byte{'i', 's', 'o', '2'}},
		{CompatibleBrand: [4]byte{'a', 'v', 'c', '1'}}, {CompatibleBrand: [4]byte{'m', 'p', '4', '1'}}}})
	length := uint32(0)
	for _, t := range tracks {
		length = max(length, t.length)
	}
	b.box(&mp4.Moov{}, func() {
		b.box(&mp4.Mvhd{Timescale: 1000, DurationV0: length, Rate: 1 << 16, Volume: 1 << 8, Matrix: upright, NextTrackID: uint32(len(tracks) + 1)})
		for _, t := range tracks {
			b.box(&mp4.Trak{}, func() { e.trak(b, t, sound, data) })
		}
	})
	return m.b, b.err
}

func (e *H264) trak(b *boxes, t *track, sound *FLAC, data uint32) {
	tkhd := &mp4.Tkhd{TrackID: t.id, DurationV0: t.length, Matrix: upright}
	tkhd.SetFlags(3) // enabled, in the movie
	var media mp4.IImmutableBox = &mp4.Vmhd{FullBox: mp4.FullBox{Flags: [3]byte{0, 0, 1}}}
	if t.kind == "soun" {
		tkhd.Volume, tkhd.AlternateGroup = 1<<8, 1
		media = &mp4.Smhd{}
	} else {
		tkhd.Width, tkhd.Height = uint32(e.w)<<16, uint32(e.h)<<16
	}
	b.box(tkhd)
	b.box(&mp4.Mdia{}, func() {
		b.box(&mp4.Mdhd{Timescale: t.rate, DurationV0: uint32(t.count), Language: [3]byte{'u' - 0x60, 'n' - 0x60, 'd' - 0x60}})
		b.box(&mp4.Hdlr{HandlerType: [4]byte([]byte(t.kind))})
		b.box(&mp4.Minf{}, func() {
			b.box(media)
			b.box(&mp4.Dinf{}, func() {
				b.box(&mp4.Dref{EntryCount: 1}, func() {
					b.box(&mp4.Url{FullBox: mp4.FullBox{Flags: [3]byte{0, 0, 1}}}) // in this file
				})
			})
			b.box(&mp4.Stbl{}, func() { e.stbl(b, t, sound, data) })
		})
	})
}

func (e *H264) stbl(b *boxes, t *track, sound *FLAC, data uint32) {
	b.box(&mp4.Stsd{EntryCount: 1}, func() {
		if t.kind == "soun" {
			// The rate in the entry has 16 bits; the one in the stream info counts.
			rate := uint32(0)
			if sound.Rate < 1<<16 {
				rate = uint32(sound.Rate) << 16
			}
			b.box(&mp4.AudioSampleEntry{SampleEntry: mp4.SampleEntry{AnyTypeBox: mp4.AnyTypeBox{Type: mp4.BoxTypeFLaC()}, DataReferenceIndex: 1},
				ChannelCount: uint16(sound.Channels), SampleSize: 16, SampleRate: rate}, func() {
				b.box(&mp4.DfLa{Blocks: append([]byte{0x80, 0, 0, byte(len(sound.StreamInfo))}, sound.StreamInfo...)})
			})
			return
		}
		sps, pps := e.SPS(), e.PPS()
		b.box(&mp4.VisualSampleEntry{SampleEntry: mp4.SampleEntry{AnyTypeBox: mp4.AnyTypeBox{Type: mp4.BoxTypeAvc1()}, DataReferenceIndex: 1},
			Width: uint16(e.w), Height: uint16(e.h), Horizresolution: 72 << 16, Vertresolution: 72 << 16, FrameCount: 1, Depth: 24, PreDefined3: -1}, func() {
			avcc := &mp4.AVCDecoderConfiguration{ConfigurationVersion: 1, Profile: sps[1], ProfileCompatibility: sps[2], Level: sps[3], LengthSizeMinusOne: 3,
				NumOfSequenceParameterSets: 1, SequenceParameterSets: []mp4.AVCParameterSet{{Length: uint16(len(sps)), NALUnit: sps}},
				NumOfPictureParameterSets: 1, PictureParameterSets: []mp4.AVCParameterSet{{Length: uint16(len(pps)), NALUnit: pps}}}
			avcc.SetType(mp4.BoxTypeAvcC())
			b.box(avcc)
			b.box(&mp4.Colr{ColourType: [4]byte{'n', 'c', 'l', 'x'}, ColourPrimaries: 1, TransferCharacteristics: 1, MatrixCoefficients: 1})
		})
	})
	n := len(t.sizes)
	times := []mp4.SttsEntry{{SampleCount: uint32(n), SampleDelta: t.each}}
	if last := uint32(t.count) - uint32(n-1)*t.each; last != t.each {
		times = []mp4.SttsEntry{{SampleCount: uint32(n - 1), SampleDelta: t.each}, {SampleCount: 1, SampleDelta: last}}
		if n == 1 {
			times = times[1:]
		}
	}
	b.box(&mp4.Stts{EntryCount: uint32(len(times)), Entries: times})
	// No stss: every frame is a whole one.
	var runs []mp4.StscEntry
	var places []uint32
	for i, c := range t.chunks {
		places = append(places, data+uint32(c.at))
		if k := uint32(c.to - c.from); len(runs) == 0 || runs[len(runs)-1].SamplesPerChunk != k {
			runs = append(runs, mp4.StscEntry{FirstChunk: uint32(i + 1), SamplesPerChunk: k, SampleDescriptionIndex: 1})
		}
	}
	b.box(&mp4.Stsc{EntryCount: uint32(len(runs)), Entries: runs})
	b.box(&mp4.Stsz{SampleCount: uint32(n), EntrySize: t.sizes})
	b.box(&mp4.Stco{EntryCount: uint32(len(places)), ChunkOffset: places})
}
