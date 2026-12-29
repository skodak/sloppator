package gen

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"testing"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// A whole video comes with 24 frames in a second, 17n+5 of them, no longer than the new one.
func TestFollowedVideo(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f, _ := st.CreateFolder(0, "x")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	rev, _, _ := st.SaveText(p.Part, "x", "edit", "")
	for _, c := range []struct {
		fps, frames, most int
		sent              int
		second, last      int // which frames of the video are the second and the last one
	}{
		{24, 49, 124, 39, 2, 39},
		{24, 49, 22, 22, 2, 22},
		{24, 5, 124, 5, 2, 5},
		{24, 4, 124, 0, 0, 0},
		{48, 60, 124, 22, 3, 43},
		{12, 20, 124, 39, 1, 20},
	} {
		film, err := clip.NewFilm(64, 32, c.fps, clip.DefaultQP)
		if err != nil {
			t.Fatal(err)
		}
		for i := range c.frames {
			film.Add(bytes.Repeat([]byte{byte(i * 4), byte(i * 4), byte(i * 4)}, 64*32))
		}
		sound, err := clip.NewFLAC(make([]byte, 16000*4*c.frames/c.fps/4*4), 16000, 2)
		if err != nil {
			t.Fatal(err)
		}
		var mp4 bytes.Buffer
		if err := film.WriteMP4(&mp4, sound); err != nil {
			t.Fatal(err)
		}
		still, _ := rgbPNG(make([]byte, 64*32*3), 64, 32)
		img := store.Image{PromptID: p.ID, RevisionID: rev.ID, Origin: Generate, Prompt: "x", Size: "64x32", Request: []byte("{}"),
			Settings: []byte(`{"fps":24,"frames":49,"sound":true}`)}
		if err := st.AddVideo(&img, mp4.Bytes(), still); err != nil {
			t.Fatal(err)
		}
		x, err := st.SourceFromImage(p.Part, img.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		v, err := followedVideo(st, x.ID, p.ID, c.most)
		if (err != nil) != (c.sent == 0) || len(v.Frames) != c.sent {
			t.Errorf("%+v: %d frames, %v", c, len(v.Frames), err)
			continue
		}
		if c.sent == 0 {
			continue
		}
		for i, want := range map[int]int{0: 1, 1: c.second, c.sent - 1: c.last} {
			b, _ := base64.StdEncoding.DecodeString(v.Frames[i])
			m, err := jpeg.Decode(bytes.NewReader(b))
			if err != nil || m.Bounds() != image.Rect(0, 0, 64, 32) {
				t.Fatal(m, err)
			}
			if r, _, _, _ := m.At(9, 9).RGBA(); max(int(r>>8), (want-1)*4)-min(int(r>>8), (want-1)*4) > 1 {
				t.Errorf("%+v: %d is not frame %d but %d", c, i+1, want, r>>8/4+1)
			}
		}
		b, err := followedAudio(st, x.ID, p.ID, c.most)
		wav, _ := base64.StdEncoding.DecodeString(b)
		if want := 44 + min(c.most*16000/24*4, 16000*4*c.frames/c.fps/4*4); err != nil || len(wav) != want {
			t.Errorf("%+v: %d bytes of sound, not %d, %v", c, len(wav), want, err)
		}
	}
	if _, err := followedVideo(st, 1, p.ID+1, 124); err == nil {
		t.Error("of another prompt")
	}
}

func TestCheckFollowed(t *testing.T) {
	ref, fast := config.Preset{Media: config.Video, Family: config.MiniMaxRefs}, config.Preset{Media: config.Video, Family: config.FastH3}
	for _, c := range []struct {
		p                        config.Preset
		pictures, videos, audios int
		ok                       bool
	}{{ref, 0, 0, 0, true}, {fast, 0, 0, 0, false}, {fast, 0, 1, 0, true}, {fast, 8, 2, 2, true}, {fast, 9, 3, 1, false}, {ref, 10, 0, 0, false}, {ref, 0, 4, 0, false}, {ref, 1, 0, 4, false}, {ref, 0, 0, 1, false}} {
		if err := CheckFollowed(c.p, c.pictures, c.videos, c.audios); (err == nil) != c.ok {
			t.Errorf("%d, %d and %d: %v", c.pictures, c.videos, c.audios, err)
		}
	}
}
