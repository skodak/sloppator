package webui

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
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
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate?prompt="+itoa(p.ID), url.Values{"text": {"It waves."}, "seconds": {"2"}}), 200)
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
	must(t, c.get("/?folder="+itoa(f.ID)+"&archive="+itoa(arc.ID)), 200, `data-stitch="`+itoa(two[0].ID)+`"`)
	must(t, c.get(path+"?"+pair(two[0].ID, two[1].ID).Encode()), 200, `data-frames="49" data-fps="24"`, "/vid/"+two[0].UUID, "/vid/"+two[1].UUID, `value="49"`, `value="1"`)
	must(t, c.get(path+"?"+pair(two[1].ID, two[0].ID).Encode()+"&name=My+film"), 200, `value="My film"`, "data-own")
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
	must(t, c.get("/archive-files/"+itoa(n.ID)+"/info"), 200, "Part 1<", "frames 1 to 47", "Part 2<", "frames 4 to 49", `data-toimage="a`+itoa(two[1].ID)+`"`)

	// Rinse and repeat, and the note comes back with Undo.
	v = pair(n.ID, two[0].ID)
	v.Set("end", "93")
	v.Set("begin", "1")
	v.Set("name", strings.Repeat("ž", 201))
	must(t, c.act(path, v), 400, "200 characters")
	v.Set("name", " My film ")
	must(t, c.act(path, v), 204)
	if files, _ := st.ArchiveFiles(arc.ID); files[len(files)-1].Name != "My film" {
		t.Errorf("%+v", files[len(files)-1])
	}
	files, _ = st.ArchiveFiles(arc.ID)
	again := "/archive-files/" + itoa(files[len(files)-1].ID) + "/info"
	must(t, c.get(again), 200, "Part 1.1<", "Part 1.2<", "frames 1 to 93")
	if _, err := st.DeleteArchiveFile(n.ID); err != nil {
		t.Fatal(err)
	}
	must(t, c.get(again), 200, "(deleted), frames 1 to 93", "Part 1.1<", "Part 1.2<") // as noted when it was made
	if err := st.UndoArchiveFile(n); err != nil {
		t.Fatal(err)
	}
	if back, _ := st.ArchiveFile(n.ID); len(back.Stitch()) != 2 {
		t.Errorf("%+v", back)
	}
}

// The browser draws the frames of a transition; they take the place of some of both videos.
func TestStitchTransition(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "ltx", Media: config.Video}}
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	arc, _ := st.CreateArchive(f.ID, "Films")
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate?prompt="+itoa(p.ID), url.Values{"text": {"It waves."}, "seconds": {"2"}}), 200)
	drain(s)
	imgs, _ := st.Images(p.ID)
	one, err := st.CopyToArchive(arc.ID, imgs[0])
	if err != nil {
		t.Fatal(err)
	}
	send := func(kind string, n, w, h int) *httptest.ResponseRecorder {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		for k, v := range map[string]string{"first": itoa(one.ID), "second": itoa(one.ID), "end": "47", "begin": "3", "transition": kind} {
			m.WriteField(k, v)
		}
		for range n {
			part, _ := m.CreateFormFile("frame", "1.png")
			part.Write(sized(t, w, h))
		}
		m.Close()
		req := httptest.NewRequest("POST", "/archives/"+itoa(arc.ID)+"/stitch", &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		return c.upload(req)
	}
	for _, x := range []struct {
		kind   string
		n      int
		frames int64
	}{{"fade", 12, 47 + 47 - 12}, {"black", 12, 47 + 47}} {
		must(t, send(x.kind, x.n, one.Width, one.Height), 204)
		files, _ := st.ArchiveFiles(arc.ID)
		film := files[len(files)-1]
		if film.Length.Milliseconds() != x.frames*1000/24 || film.Lineage.Transition != x.kind || film.Lineage.TransitionFrames != x.n || len(film.Stitch()) != 2 {
			t.Errorf("%s: %+v", x.kind, film)
		}
		must(t, c.get("/archive-files/"+itoa(film.ID)+"/info"), 200, x.kind+", 12 frames")
	}
	must(t, send("melt", 12, one.Width, one.Height), 400, "no such transition")
	must(t, send("fade", 49, one.Width, one.Height), 400, "no such transition")
	must(t, send("fade", 48, one.Width, one.Height), 400, "too short")
	must(t, send("fade", 12, 16, 16), 400, "broken")
	must(t, send("", 0, 1, 1), 204) // none
}

// Cuts throw pieces out; more than one new video get numbers.
func TestSplit(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "ltx", Media: config.Video}}
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	arc, _ := st.CreateArchive(f.ID, "Films")
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate?prompt="+itoa(p.ID), url.Values{"text": {"It waves."}, "seconds": {"2"}}), 200)
	drain(s)
	imgs, _ := st.Images(p.ID)
	one, err := st.CopyToArchive(arc.ID, imgs[0])
	if err != nil {
		t.Fatal(err)
	}
	path := "/archive-files/" + itoa(one.ID) + "/split"
	must(t, c.get("/col/arcstage?archive="+itoa(arc.ID)), 200, `hx-get="`+path+`"`)
	must(t, c.get(path), 200, `data-frames="49"`, " cut")
	send := func(pieces, each, name string, stills int) *httptest.ResponseRecorder {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		m.WriteField("pieces", pieces)
		m.WriteField("each", each)
		m.WriteField("name", name)
		for range stills {
			part, _ := m.CreateFormFile("still", "still.png")
			part.Write(sized(t, one.Width, one.Height))
		}
		m.Close()
		req := httptest.NewRequest("POST", path, &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		return c.upload(req)
	}
	must(t, send("11-30", "", "Middle", 1), 204)
	must(t, send("1-10,41-49", "", "Ends", 1), 204)
	must(t, send("1-10,41-49", "1", "Bit", 2), 204)
	files, _ := st.ArchiveFiles(arc.ID)
	want := []struct {
		name          string
		frames, parts int64
	}{{"Middle", 20, 1}, {"Ends", 19, 2}, {"Bit 1", 10, 1}, {"Bit 2", 9, 1}}
	if len(files) != 1+len(want) {
		t.Fatalf("%d files", len(files))
	}
	for i, w := range want {
		if g := files[i+1]; g.Name != w.name || g.Length.Milliseconds() != w.frames*1000/24 || int64(len(g.Stitch())) != w.parts || g.Stitch()[0].ID != one.ID || g.Stitch()[0].Origin == nil {
			t.Errorf("%+v", g)
		}
	}
	must(t, c.get("/archive-files/"+itoa(files[4].ID)+"/info"), 200, "frames 41 to 49", "seed ")
	for _, no := range []string{"", "0-5", "5-4", "1-50", "1-10,10-20", "20-30,1-5", "x"} {
		must(t, send(no, "", "", 1), 400)
	}
	must(t, send("1-10,41-49", "1", "", 1), 400, "broken")
	if again, _ := st.ArchiveFiles(arc.ID); len(again) != len(files) {
		t.Errorf("%d files", len(again))
	}
}

// From a film back to the prompts it came from, also when the parts and the originals are gone, and from an original to its copies.
func TestTrace(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "ltx", Media: config.Video}}
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	arc, _ := st.CreateArchive(f.ID, "Films")
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate?prompt="+itoa(p.ID), url.Values{"text": {"It waves."}, "seconds": {"2"}, "seeds": {"77, 88"}}), 200)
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
	second := imgs[1]
	v := url.Values{"first": {itoa(two[0].ID)}, "second": {itoa(two[1].ID)}, "end": {"47"}, "begin": {"4"}, "name": {"Film"}}
	must(t, c.act("/archives/"+itoa(arc.ID)+"/stitch", v), 204)
	files, _ := st.ArchiveFiles(arc.ID)
	film := "/archive-files/" + itoa(files[2].ID) + "/info"
	seed := ", seed " + itoa(second.Seed)
	must(t, c.get(film), 200, "Part 2<", `data-toimage="`+itoa(second.ID)+`"`, "video #"+itoa(second.ID)+", rev1 of #"+itoa(p.ID), seed)
	must(t, c.get("/col/arcstage?archive="+itoa(arc.ID)+"&item="+itoa(two[1].ID)), 200, "from video #"+itoa(second.ID), "image="+itoa(second.ID))
	must(t, c.get("/dlg/image/"+itoa(second.ID)+"/info"), 200, "Copied to", "in the archive Films", `data-toimage="a`+itoa(two[1].ID)+`"`)
	must(t, c.get("/archive-files/"+itoa(two[1].ID)+"/info"), 200, "Stitched into", "Film")

	// The part goes, then the original, then the prompt: each time as much is told as there is.
	if _, err := st.DeleteArchiveFile(two[1].ID); err != nil {
		t.Fatal(err)
	}
	must(t, c.get(film), 200, "item #"+itoa(two[1].ID)+" (deleted), frames 4 to 49, file "+two[1].UUID, `data-toimage="`+itoa(second.ID)+`"`, seed)
	if _, err := st.DeleteImage(second.ID); err != nil {
		t.Fatal(err)
	}
	must(t, c.get(film), 200, "video #"+itoa(second.ID)+" (deleted), ", ">rev1 of #"+itoa(p.ID)+"<", "diff="+itoa(second.RevisionID), seed)
	if err := st.DeletePrompt(p.ID); err != nil {
		t.Fatal(err)
	}
	must(t, c.get(film), 200, "(deleted with its prompt #"+itoa(p.ID)+")"+seed)
	must(t, c.get("/col/arcstage?archive="+itoa(arc.ID)+"&item="+itoa(two[0].ID)), 200)
	// Who deletes a prompt wants its words gone.
	var words int
	if err := st.DB.QueryRow(`SELECT count(*) FROM archive_files WHERE lineagejson LIKE '%waves%' OR lineagejson LIKE '%name%'`).Scan(&words); err != nil || words != 0 {
		t.Errorf("%d lineages with words, %v", words, err)
	}

	// An edit that starts from an archive item knows it, and the item knows the edit.
	pic, _ := st.AddArchiveFile(arc.ID, pngBytes(t), "Hat", 0)
	e, _ := st.CreateEmptyPrompt(f.ID)
	must(t, c.act("/parts/"+partOf(itoa(e.ID))+"/sources", url.Values{"file": {itoa(pic.ID)}}), 204)
	all, err := st.Sources(e.Part)
	if err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
	base := all[0]
	must(t, c.get("/sources/"+itoa(base.ID)+"/info"), 200, "Copy of", `data-toimage="a`+itoa(pic.ID)+`"`, "Hat")
	must(t, c.get("/archive-files/"+itoa(pic.ID)+"/info"), 200, "Source of", ">#"+itoa(e.ID)+"<")
	if _, err := st.DeleteArchiveFile(pic.ID); err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/sources/"+itoa(base.ID)+"/info"), 200, "archive item #"+itoa(pic.ID)+" (deleted), file "+pic.UUID)
}

// Any image remembers what it was made from, also after a delete and its Undo.
func TestLineageKept(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, v, _ := newPrompt(st, f.ID, "a possum")
	add := func(origin string, seed, from int64) store.Image {
		t.Helper()
		img := store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Origin: origin, Seed: seed, PresetName: "krea", Size: "32x16", Request: []byte(`{}`)}
		img.SourceImageID.Int64, img.SourceImageID.Valid = from, from != 0
		if err := st.AddImage(&img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		return img
	}
	first := add("generate", 5, 0)
	second := add("regenerate", 6, first.ID)
	third := add("regenerate", 7, second.ID)
	// A gap in the middle: what is before it is still shown and linked.
	if _, err := st.DeleteImage(second.ID); err != nil {
		t.Fatal(err)
	}
	early, _ := st.CreateArchive(f.ID, "Early")
	third, _ = st.Image(third.ID)
	gap, err := st.CopyToArchive(early.ID, third)
	if err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/archive-files/"+itoa(gap.ID)+"/info"), 200, "seed 7, krea", "image #"+itoa(second.ID)+" (deleted), ", "seed 6, file "+second.UUID, `data-toimage="`+itoa(first.ID)+`"`, "seed 5, krea")
	if _, err := st.DeleteImage(first.ID); err != nil {
		t.Fatal(err)
	}
	d, err := st.DeleteImage(third.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UndoDelete(d); err != nil {
		t.Fatal(err)
	}
	back, _ := st.Image(third.ID)
	if o := back.Lineage.Origin; o == nil || o.Seed != 6 || o.From == nil || o.From.Seed != 5 || o.From.From != nil {
		t.Errorf("%+v", back.Lineage)
	}
	arc, _ := st.CreateArchive(f.ID, "A")
	cp, err := st.CopyToArchive(arc.ID, back)
	if err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/archive-files/"+itoa(cp.ID)+"/info"), 200, "Copy of<", "seed 7, krea", "Regenerated from<", "seed 6, file "+second.UUID, "seed 5, file "+first.UUID)
}

// Whatever makes a copy takes the lineage along: a video, a frame of it that begins the next prompt, the video made of
// that, its copy in an archive. All of it is still told when everything before is gone.
func TestLineage(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "ltx", Media: config.Video}}
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	make := func(p int64, seed string) store.Image {
		t.Helper()
		must(t, c.act("/parts/"+partOf(itoa(p))+"/generate?prompt="+itoa(p), url.Values{"text": {"It waves."}, "seconds": {"2"}, "seeds": {seed}}), 200)
		drain(s)
		imgs, _ := st.Images(p)
		return imgs[0]
	}
	first := make(p.ID, "77")
	next, err := st.ContinueVideo(first, sized(t, 704, 448), 30, "ltx")
	if err != nil {
		t.Fatal(err)
	}
	second := make(next.ID, "88")
	arc, _ := st.CreateArchive(f.ID, "Films")
	cp, err := st.CopyToArchive(arc.ID, second)
	if err != nil {
		t.Fatal(err)
	}
	info := "/archive-files/" + itoa(cp.ID) + "/info"
	must(t, c.get(info), 200, "Copy of<", ", seed 88", "Begins with<", "Frame 30 of<", ", seed 77", `data-toimage="`+itoa(first.ID)+`"`)
	if err := st.DeletePrompt(p.ID); err != nil {
		t.Fatal(err)
	}
	begin, err := st.Sources(next.Part)
	if err != nil || len(begin) != 1 {
		t.Fatal(begin, err)
	}
	must(t, c.get("/sources/"+itoa(begin[0].ID)+"/info"), 200, "Frame used", "30 of 49", "Copy of<", "(deleted with its prompt #"+itoa(p.ID)+"), seed 77")
	if err := st.DeletePrompt(next.ID); err != nil {
		t.Fatal(err)
	}
	must(t, c.get(info), 200, "(deleted with its prompt #"+itoa(next.ID)+"), seed 88", "Frame 30 of<", "(deleted with its prompt #"+itoa(p.ID)+"), seed 77")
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
