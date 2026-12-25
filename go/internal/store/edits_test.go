package store

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func grayPNG(t *testing.T, w, h int, c uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = color.Gray{Y: c}.Y
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A new prompt, copied before it has anything.
func TestCopyEmptyPrompt(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEmptyPrompt(f.ID)
	cp, err := st.CopyPrompt(p.ID)
	if err != nil || cp.ID == p.ID {
		t.Fatal(cp, err)
	}
}

func TestLastViewed(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "x")
	var ids []int64
	for range 4 {
		img := Image{PromptID: p.ID, RevisionID: v.ID, Origin: "generate", Size: "8x8", Request: []byte("{}")}
		if err := st.AddImage(&img, grayPNG(t, 8, 8, 1)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, img.ID)
	}
	e, _ := st.CreateEmptyPrompt(f.ID)
	st.SourceFromImage(e.ID, ids[0], true)
	before, _ := st.Stamp()
	st.MarkViewed(ids[2])
	st.MarkViewed(ids[0])
	if after, _ := st.Stamp(); after != before {
		t.Error("looking refreshes the other tabs")
	}
	ims, err := st.LastViewedPictures(3)
	if err != nil || len(ims) != 3 || ims[0].ID != ids[0] || ims[1].ID != ids[2] || ims[2].ID != ids[3] {
		t.Fatalf("%+v %v", ims, err)
	}
}
