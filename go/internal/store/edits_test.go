package store

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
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

func fileOf(st *Store, img Image) string { return filepath.Join(st.Dir, filepath.FromSlash(img.File)) }

func TestEditPrompt(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	a, av, _ := st.CreatePrompt(f.ID, "A cook.", "edit")
	st.CreatePrompt(f.ID, "last", "edit")
	src := Image{PromptID: a.ID, VersionID: av.ID, Origin: "generate", Size: "64x32", Request: []byte("{}")}
	if err := st.AddImage(&src, grayPNG(t, 64, 32, 9)); err != nil {
		t.Fatal(err)
	}

	p, err := st.CreateEditPrompt(f.ID)
	if err != nil || !p.Edits() || p.Position != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := st.BaseImage(p); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, _, err := st.SaveText(p.ID, "Remove the spoon.", "edit", ""); err == nil {
		t.Fatal("a text before the image")
	}
	if _, err := st.SetStart(a.ID, grayPNG(t, 8, 8, 1), 0, ""); err == nil {
		t.Fatal("a start image for an ordinary prompt")
	}
	if _, err := st.SetStart(p.ID, []byte("no png"), 0, ""); err == nil {
		t.Fatal("a start that is no PNG")
	}
	data, _ := os.ReadFile(fileOf(st, src))
	start, err := st.SetStart(p.ID, data, src.ID, "copy of image #1")
	if err != nil || start.Size != "64x32" || start.SourceImageID.Int64 != src.ID || !start.Seen {
		t.Fatalf("%+v %v", start, err)
	}
	if _, err := st.SetStart(p.ID, data, src.ID, ""); err == nil {
		t.Fatal("a second start image")
	}
	// Its note (a file's name, or what it copies) is found by search, as other notes.
	if res, err := st.Search("copy of image", 10); err != nil || len(res.Prompts) != 1 || res.Prompts[0].ID != p.ID || !res.Prompts[0].InNote {
		t.Errorf("start note not found: %+v %v", res.Prompts, err)
	}
	if v, _ := st.LatestVersion(p.ID); v.Number != 0 || v.Text != "" || v.Note != "copy of image #1" {
		t.Fatalf("%+v", v)
	}

	// The start stays, whatever is tried.
	if _, err := st.DeleteImage(start.ID); !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}
	if _, err := st.DeleteVersion(start.VersionID); !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}
	// Its original may go.
	if _, err := st.DeleteImage(src.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fileOf(st, start)); err != nil {
		t.Fatal(err)
	}

	v, _, err := st.SaveText(p.ID, "Remove the spoon.", "edit", "")
	if err != nil || v.Number != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	res := Image{PromptID: p.ID, VersionID: v.ID, Origin: "edit", Size: "64x32", Request: []byte("{}")}
	if err := st.AddImage(&res, data); err != nil {
		t.Fatal(err)
	}
	base := func() int64 {
		t.Helper()
		p, err := st.Prompt(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		img, err := st.BaseImage(p)
		if err != nil {
			t.Fatal(err)
		}
		return img.ID
	}
	if base() != start.ID {
		t.Fatal("not the start image")
	}
	if err := st.SetBase(res.ID); err != nil || base() != res.ID {
		t.Fatal(err, base())
	}
	// Deleted, the start image is next again; Undo brings it back as it was.
	d, err := st.DeleteImage(res.ID)
	if err != nil || base() != start.ID {
		t.Fatal(err, base())
	}
	if err := st.UndoDelete(d); err != nil || base() != d.Image.ID {
		t.Fatal(err, base())
	}
	if err := st.SetBase(start.ID); err != nil || base() != start.ID {
		t.Fatal(err, base())
	}
	if p, _ := st.Prompt(p.ID); p.Base.Valid {
		t.Error("the start image is stored as base")
	}
	other := Image{PromptID: a.ID, VersionID: av.ID, Origin: "generate", Size: "64x32", Request: []byte("{}")}
	if err := st.AddImage(&other, data); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBase(other.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}

	// A copy has its own file of the start image, and the text as rev1.
	cp, err := st.CopyPrompt(p.ID)
	if err != nil || !cp.Edits() {
		t.Fatal(cp, err)
	}
	if v, _ := st.LatestVersion(cp.ID); v.Number != 1 || v.Text != "Remove the spoon." {
		t.Fatalf("%+v", v)
	}
	ci, err := st.BaseImage(cp)
	if err != nil || ci.Origin != "start" || ci.File == start.File {
		t.Fatalf("%+v %v", ci, err)
	}
	if ims, _ := st.Images(cp.ID); len(ims) != 1 {
		t.Fatalf("%d images", len(ims))
	}
	// Edits are not drawn with the folder.
	if ps, _ := st.BatchPrompts(f.ID, true); len(ps) != 2 {
		t.Fatalf("%d prompts in a batch", len(ps))
	}
	if err := st.DeletePrompt(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fileOf(st, start)); !os.IsNotExist(err) {
		t.Fatal("the start image stayed behind", err)
	}
	if _, err := os.Stat(fileOf(st, ci)); err != nil {
		t.Fatal(err)
	}
}

// A new edit, copied before it has anything.
func TestCopyEmptyEdit(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEditPrompt(f.ID)
	cp, err := st.CopyPrompt(p.ID)
	if err != nil || !cp.Edits() || cp.ID == p.ID {
		t.Fatal(cp, err)
	}
}

func TestLastViewed(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := st.CreatePrompt(f.ID, "x", "edit")
	var ids []int64
	for range 4 {
		img := Image{PromptID: p.ID, VersionID: v.ID, Origin: "generate", Size: "8x8", Request: []byte("{}")}
		if err := st.AddImage(&img, grayPNG(t, 8, 8, 1)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, img.ID)
	}
	e, _ := st.CreateEditPrompt(f.ID)
	st.SetStart(e.ID, grayPNG(t, 8, 8, 1), ids[0], "")
	before, _ := st.Stamp()
	st.MarkViewed(ids[2])
	st.MarkViewed(ids[0])
	if after, _ := st.Stamp(); after != before {
		t.Error("looking refreshes the other tabs")
	}
	ims, err := st.LastViewed(3)
	if err != nil || len(ims) != 3 || ims[0].ID != ids[0] || ims[1].ID != ids[2] || ims[2].ID != ids[3] {
		t.Fatalf("%+v %v", ims, err)
	}
}
