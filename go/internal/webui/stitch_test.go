package webui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

func TestStitch(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "ltx", Media: config.Video}}
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	arc, _ := st.CreateArchive(f.ID, "Films")
	for range 2 {
		must(t, c.act("/prompts/"+itoa(p.ID)+"/generate?prompt="+itoa(p.ID), url.Values{"text": {"It waves."}, "seconds": {"2"}}), 200)
	}
	drain(s)
	imgs, _ := st.Images(p.ID)
	var two []store.ArchiveFile
	for _, i := range imgs {
		a, err := st.CopyToArchive(arc.ID, i)
		if err != nil {
			t.Fatal(err)
		}
		two = append(two, a)
	}
	pic, err := st.AddArchiveFile(arc.ID, pngBytes(t), "still", 0)
	if err != nil || len(two) != 2 {
		t.Fatal(two, err)
	}
	path := "/archives/" + itoa(arc.ID) + "/stitch"
	pair := func(a, b int64) url.Values { return url.Values{"first": {itoa(a)}, "second": {itoa(b)}} }
	must(t, c.get("/?folder="+itoa(f.ID)+"&archive="+itoa(arc.ID)), 200, "data-stitch")
	must(t, c.get(path+"?"+pair(two[0].ID, two[1].ID).Encode()), 200, `data-frames="49" data-fps="24"`, "/vid/"+two[0].UUID, "/vid/"+two[1].UUID, `value="49"`, `value="1"`)
	must(t, c.get(path+"?"+pair(two[0].ID, pic.ID).Encode()), 400, "two videos")
	must(t, c.get(path+"?"+pair(two[0].ID, 99).Encode()), 404)

	v := pair(two[0].ID, two[1].ID)
	v.Set("end", "47")
	v.Set("begin", "50")
	must(t, c.act(path, v), 400, "no such frame")
	v.Set("begin", "4")
	rec := c.act(path, v)
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("HX-Trigger"), "mig:stitched") {
		t.Fatalf("%d %s %v", rec.Code, rec.Body, rec.Header())
	}
	files, _ := st.ArchiveFiles(arc.ID)
	n := files[len(files)-1]
	if len(files) != 4 || !n.Video() || n.Length.Milliseconds() != 93*1000/24 || n.Size() != two[0].Size() || n.Name != two[0].Name {
		t.Errorf("%d %+v", len(files), n)
	}
	if parts := n.Stitch(); len(parts) != 2 || parts[0].To != 47 || parts[1].From != 4 || parts[1].To != 49 || parts[1].ID != two[1].ID {
		t.Errorf("%+v", parts)
	}
	if rec := c.get("/vid/" + n.UUID); rec.Code != 200 || rec.Header().Get("Content-Type") != "video/mp4" {
		t.Errorf("%d", rec.Code)
	}
	must(t, c.get("/col/archive?archive="+itoa(arc.ID)), 200, "stitched from", "(frames 1 to 47)", "(frames 4 to 49)")

	// Rinse and repeat, and the note comes back with Undo.
	v = pair(n.ID, two[0].ID)
	v.Set("end", "93")
	v.Set("begin", "1")
	must(t, c.act(path, v), 204)
	if _, err := st.DeleteArchiveFile(n.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.UndoArchiveFile(n); err != nil {
		t.Fatal(err)
	}
	if back, _ := st.ArchiveFile(n.ID); len(back.Stitch()) != 2 {
		t.Errorf("%+v", back)
	}
}

func TestStitchName(t *testing.T) {
	for _, c := range [][3]string{{"a", "b", "a + b"}, {"a + b", "c", "a + b + c"}, {"a", "a", "a"}, {"", "b", "(no name) + b"}} {
		if got := stitchName(c[0], c[1]); got != c[2] {
			t.Errorf("%q", got)
		}
	}
	if n := len([]rune(stitchName(strings.Repeat("ž", 150), strings.Repeat("y", 150)))); n != 200 {
		t.Error(n)
	}
}
