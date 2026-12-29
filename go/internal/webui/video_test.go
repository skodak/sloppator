package webui

import (
	"bytes"
	"encoding/base64"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

type archived struct{ store.ArchiveFile }

// has tells whether all of its files are there; false also when only some are.
func (a archived) has(dir string) bool {
	base := filepath.Join(dir, strings.TrimSuffix(filepath.FromSlash(a.File), ".mp4"))
	for _, ext := range []string{".mp4", ".png", ".thumb.jpg"} {
		if _, err := os.Stat(base + ext); err != nil {
			return false
		}
	}
	return true
}

func TestVideo(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	folder := "?folder=" + itoa(f.ID)

	// Without a model preset for videos nothing speaks of them.
	if body := must(t, c.get("/"+folder), 200, "Add image prompt"); strings.Contains(body, "Add video prompt") {
		t.Error("a video prompt without a video model")
	}
	s.models.info = mlx.Info{Models: []mlx.Model{{ID: "ltx", Kind: mlx.KindVideo}, {ID: "qwen", Kind: mlx.KindImage}}}
	s.models.at, s.models.endpoint, s.models.key = time.Now(), s.cfg().Endpoint, s.cfg().APIKey
	must(t, c.get("/?settings=server"), 200, "Video models", "ltx")
	if rec := c.act("/settings/preset/new?settings=server", url.Values{"model": {"ltx"}}); rec.Code >= 300 {
		t.Fatalf("+ Use: %d %s", rec.Code, rec.Body)
	}
	if p := s.cfg().Presets["LTX-Video"]; p.Media != config.Video || p.Model != "ltx" {
		t.Fatalf("preset %+v of %v", p, s.cfg().Presets)
	}
	s.cfg().Web.Listen = "" // read again from the file
	page := must(t, c.get("/?settings=preset&preset=LTX-Video"), 200, "Video model preset")
	if strings.Contains(page, `name="steps"`) || !strings.Contains(page, "Add LoRA") {
		t.Error("the page of a video preset has LoRAs, but no steps")
	}

	must(t, c.get("/"+folder), 200, "Add video prompt")
	c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "media": {"video"}})
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 1 || !ps[0].Video() {
		t.Fatalf("prompts %+v", ps)
	}
	pid := itoa(ps[0].ID)
	q := folder + "&prompt=" + pid
	page = must(t, c.get("/"+q), 200, "Video:", `<option value="768x512" selected>`, `<option value="4" selected>4 s`, `8 s</option>
    <optgroup label="Needs a lot of memory"><option value="12">12 s`, "LTX-Video (inherited)", "No videos yet.")
	if strings.Contains(page, `id="aibar"`) || strings.Contains(page, `name="guidance"`) {
		t.Error("a video prompt has what is only for images")
	}

	gen := func(v url.Values) int {
		v.Set("text", "A possum opens a biscuit tin.\nIt rattles.")
		v.Set("asap", "1")
		return c.act("/parts/"+partOf(pid)+"/generate"+q, v).Code
	}
	for _, v := range []url.Values{{"size": {"1920x1088"}, "seconds": {"8"}}, {"size": {"700x400"}, "seconds": {"2"}}, {"size": {"1024x576"}, "seconds": {"20"}}, {"seconds": {"21"}}} {
		if code := gen(v); code != 400 {
			t.Errorf("%v: %d", v, code)
		}
	}
	if code := gen(url.Values{"size": {"448x704"}, "seconds": {"2"}, "seeds": {"7"}, "preset": {"LTX-Video"}}); code != 200 {
		t.Fatalf("generate: %d", code)
	}
	drain(s)
	if len(fake.films) != 1 {
		t.Fatalf("requests %+v", fake.films)
	}
	if r := fake.films[0]; r.Model != "ltx" || r.Width != 448 || r.Height != 704 || r.Frames != 49 || r.Seed != 7 || r.Prompt != "A possum opens a biscuit tin.\nIt rattles." {
		t.Errorf("sent %+v", r)
	}
	imgs, _ := st.Images(ps[0].ID)
	if len(imgs) != 1 {
		jobs, _ := st.RecentJobs(5)
		t.Fatalf("no video: %+v", jobs)
	}
	v := imgs[0]
	if !v.Video() || v.Size != "32x16" || v.Length.Round(time.Second) != 2*time.Second || strings.Contains(string(v.Request), "preview") {
		t.Errorf("stored %+v %s", v, v.Request)
	}

	rec := c.get("/vid/" + v.UUID)
	if b := rec.Body.Bytes(); rec.Code != 200 || rec.Header().Get("Content-Type") != "video/mp4" || len(b) < 100 || string(b[4:8]) != "ftyp" {
		t.Errorf("/vid: %d %v", rec.Code, rec.Header())
	}
	if rec := c.get("/img/" + v.UUID); rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("the still: %v", rec.Header())
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "media-src 'self'") {
		t.Error(csp)
	}
	at := q + "&image=" + itoa(v.ID)
	page = must(t, c.get("/"+at), 200, `src="/vid/`+v.UUID, "playmark", "<span>2 s</span>", `<option value="custom" selected>`, `value="448x704"`, `<option value="2" selected>`)
	for _, no := range []string{"/redraw", `href="/img/`, "/edit?"} {
		if strings.Contains(page, no) {
			t.Errorf("a video offers %s", no)
		}
	}
	must(t, c.get("/dlg/image/"+itoa(v.ID)+"/info"), 200, "2.0 s, 24 frames a second")
	must(t, c.get("/col/sloppit"), 200)

	// What does not take videos yet says so, and makes nothing.
	if rec := c.act("/collect", url.Values{"id": {itoa(v.ID)}, "folder": {itoa(f.ID)}, "title": {"X"}}); rec.Code < 400 {
		t.Errorf("collect: %d", rec.Code)
	}
	if cs, _ := st.Collections(0); len(cs) != 0 {
		t.Errorf("collections %+v", cs)
	}

	must(t, c.get("/archive-copy"+at+"&id="+itoa(v.ID)), 200, "this video")
	if rec := c.act("/archive-copy", url.Values{"id": {itoa(v.ID)}, "folder": {itoa(f.ID)}, "title": {"Clips"}}); rec.Code >= 400 {
		t.Fatalf("archive: %d %s", rec.Code, rec.Body)
	}
	arcs, _ := st.Archives(0)
	files, _ := st.ArchiveFiles(arcs[0].ID)
	if len(files) != 1 {
		t.Fatalf("archive files %+v", files)
	}
	arc := archived{files[0]}
	page = must(t, c.get("/"+folder+"&archive="+itoa(arc.ArchiveID)), 200, `data-film="/vid/`+arc.UUID, "playmark")
	if strings.Contains(page, "/edit\"") {
		t.Error("the brush on a video")
	}
	if rec := c.get("/vid/" + arc.UUID); rec.Code != 200 || rec.Header().Get("Content-Type") != "video/mp4" {
		t.Errorf("archived /vid: %d", rec.Code)
	}
	if rec := c.get("/arc/" + arc.UUID); rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("archived still: %v", rec.Header())
	}
	if rec := c.act("/archive-files/"+itoa(arc.ID)+"/edit", url.Values{"folder": {itoa(f.ID)}}); rec.Code < 400 {
		t.Errorf("edit of an archived video: %d", rec.Code)
	}
	if ps, _ := st.LastViewedPictures(9); len(ps) != 0 {
		t.Errorf("videos offered to edits: %+v", ps)
	}
	gone := must(t, c.act("/archive-files/"+itoa(arc.ID)+"/delete", nil), 200, "Video deleted.")
	if arc.has(st.Dir) {
		t.Error("archived file still there")
	}
	k := strings.Index(gone, `hx-post="/archive-undo/`) + len(`hx-post="/archive-undo/`)
	c.act("/archive-undo/"+gone[k:k+strings.IndexByte(gone[k:], '"')], nil)
	if !arc.has(st.Dir) {
		t.Error("Undo did not bring back all files")
	}

	r, err := store.Examine(st.Dir, func(string) bool { return true })
	if err != nil || len(r.Problems) != 0 {
		t.Errorf("doctor: %v %v", r, err)
	}

	// Delete and Undo take all three files along.
	base := filepath.Join(st.Dir, strings.TrimSuffix(filepath.FromSlash(v.File), ".mp4"))
	there := func() (n int) {
		for _, ext := range []string{".mp4", ".png", ".thumb.jpg"} {
			if _, err := os.Stat(base + ext); err == nil {
				n++
			}
		}
		return n
	}
	if there() != 3 {
		t.Fatalf("%d files", there())
	}
	body := must(t, c.act("/images/delete"+at, url.Values{"id": {itoa(v.ID)}}), 200, "Video deleted.")
	if there() != 0 {
		t.Errorf("%d files left", there())
	}
	i := strings.Index(body, `hx-post="/undo/`) + len(`hx-post="/undo/`)
	c.act("/undo/"+body[i:i+strings.IndexByte(body[i:], '"')], nil)
	if back, err := st.Image(v.ID); err != nil || there() != 3 || back.Length != v.Length || !back.Video() || string(back.Settings) != string(v.Settings) {
		t.Errorf("back: %+v %v, %d files", back, err, there())
	}
	if cp, err := st.CopyPrompt(ps[0].ID); err != nil || !cp.Video() {
		t.Errorf("copy %+v %v", cp, err)
	}
	if _, err := st.DeleteRevision(v.RevisionID); err != nil {
		t.Fatal(err)
	}
	if there() != 0 {
		t.Errorf("%d files left by the revision", there())
	}

	// The copy in the archive is still there, with a file of its own.
	arc.ArchiveFile, _ = st.ArchiveFile(arc.ID)
	if arc.SourceImageID.Valid || !arc.Video() || arc.Length != v.Length || !arc.has(st.Dir) {
		t.Errorf("archived %+v", arc)
	}
}

// A video that begins with an image has a copy of it, which stays when the image goes.
func TestVideoFromImage(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"img": {Model: "qwen"}, "ltx": {Model: "ltx", Media: config.Video}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	v, _ := st.AddRevision(p.Part, "a possum", "edit", "")
	src := store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "a possum", Request: []byte(`{}`), PresetName: "img", Size: "16x16"}
	if err := st.AddImage(&src, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	st.SetPromptPreset(p.ID, "img")
	at := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	video := "/images/" + itoa(src.ID) + "/video"
	must(t, c.get("/"+at), 200, video)
	must(t, c.get(video), 200, "Make a video from this image", `hx-post="`+video+`"`)
	if rec := c.act(video, url.Values{"folder": {itoa(f.ID)}, "open": {"1"}}); rec.Code >= 400 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 2 || !ps[1].Video() || ps[1].PresetName.Valid || ps[1].Images != 0 {
		t.Fatalf("prompts %+v", ps)
	}
	id := ps[1].ID
	_, first, last, err := mediaOf(st, id)
	if err != nil || first == nil || last != nil {
		t.Fatalf("start images %v %v %v", first, last, err)
	}
	start := *first
	if start.UUID == src.UUID {
		t.Fatalf("start %+v", start)
	}
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(id)
	// A square picture gets a square video.
	must(t, c.get("/"+q), 200, `<option value="640x640" selected>`, "Source image", "What happens from this picture on")
	if d, err := st.DeleteImage(src.ID); err != nil {
		t.Fatal(err)
	} else {
		st.ForgetDeleted(d)
	}
	if rec := c.act("/parts/"+partOf(itoa(id))+"/generate"+q, url.Values{"text": {"It waves."}, "seconds": {"2"}, "size": {"640x640"}, "asap": {"1"}}); rec.Code != 200 {
		t.Fatalf("generate: %d %s", rec.Code, rec.Body)
	}
	drain(s)
	if len(fake.films) != 1 || fake.films[0].First == "" || fake.films[0].Width != 640 {
		t.Fatalf("sent %+v", fake.films)
	}
	imgs, _ := st.Images(id)
	if len(imgs) != 1 || !imgs[0].Video() || imgs[0].SourceID.Int64 != start.ID {
		t.Fatalf("images %+v", imgs)
	}
	if want := `"first_frame_image":{"source_id":` + itoa(start.ID) + `}`; !strings.Contains(string(imgs[0].Request), want) {
		t.Errorf("request %s", imgs[0].Request)
	}
	if page := must(t, c.get("/"+q+"&image="+itoa(imgs[0].ID)), 200, "/vid/"); strings.Contains(page, "/redraw") {
		t.Error("the slot machine beside a video")
	}
	must(t, c.get("/dlg/image/"+itoa(imgs[0].ID)+"/info"), 200, "Begins with", `data-toimage="s`+itoa(start.ID)+`"`)
	if rec := c.act("/images/"+itoa(imgs[0].ID)+"/video", url.Values{"folder": {itoa(f.ID)}}); rec.Code < 400 {
		t.Errorf("a video of a video: %d", rec.Code)
	}
	if ps, _ := st.Prompts(f.ID); len(ps) != 2 || ps[1].Images != 1 {
		t.Errorf("prompts %+v", ps)
	}
	cp, err := st.CopyPrompt(id)
	if err != nil {
		t.Fatal(err)
	}
	if all, first, _, err := mediaOf(st, cp.ID); err != nil || len(all) != 1 || first == nil || !cp.Video() {
		t.Errorf("copy: %+v %v %v", cp, all, err)
	}

	a, _ := st.CreateArchive(f.ID, "A")
	file, _ := st.AddArchiveFile(a.ID, pngBytes(t), "photo", 0)
	arc := "/archive-files/" + itoa(file.ID) + "/video"
	must(t, c.get("/?folder="+itoa(f.ID)+"&archive="+itoa(a.ID)), 200, arc)
	if rec := c.act(arc, url.Values{"folder": {itoa(f.ID)}}); rec.Code >= 400 {
		t.Errorf("from an archive: %d %s", rec.Code, rec.Body)
	}
	must(t, c.get(arc), 200, "add it to a video prompt", `hx-post="/prompts/`+itoa(id)+`/sources" hx-vals='{"file":"`+itoa(file.ID)+`"}'`)
	if rec := c.act("/parts/"+partOf(itoa(id))+"/sources", url.Values{"file": {itoa(file.ID)}}); rec.Code >= 400 {
		t.Errorf("add to a prompt: %d %s", rec.Code, rec.Body)
	}
	if all, _, _, _ := mediaOf(st, id); len(all) != 2 {
		t.Errorf("%d start images", len(all))
	}
	if ps, _ := st.Prompts(f.ID); len(ps) != 4 {
		t.Errorf("%d prompts", len(ps))
	}
}

// A video prompt can have any number of start images; each can begin or end the next videos.
func TestStartImages(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "ltx", Media: config.Video}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	gen := func() mlx.VideoRequest {
		t.Helper()
		if rec := c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"It waves."}, "seconds": {"2"}, "asap": {"1"}}); rec.Code != 200 {
			t.Fatalf("generate: %d %s", rec.Code, rec.Body)
		}
		drain(s)
		return fake.films[len(fake.films)-1]
	}
	must(t, c.get("/"+q), 200, "Source media", "/parts/"+partOf(pid)+"/sources")
	if r := gen(); r.First != "" || r.Last != "" {
		t.Error("a video without start images has one")
	}
	must(t, c.get("/parts/"+partOf(pid)+"/sources"), 200, "Add to the source media", `data-upload="/parts/`+partOf(pid)+`/sources"`)
	for _, n := range []string{"a.png", "b.png", "c.png"} { // also after the first text
		if rec := c.sendFile("/parts/"+partOf(pid)+"/sources", n, pngBytes(t)); rec.Code >= 400 {
			t.Fatalf("%s: %d %s", n, rec.Code, rec.Body)
		}
	}
	all, first, last, err := mediaOf(st, p.ID)
	if err != nil || len(all) != 3 || len(all.Used()) != 3 || first == nil || first.ID != all[0].ID || last == nil || last.ID != all[1].ID { // what is added is used
		t.Fatalf("%d %v %v %v", len(all), first, last, err)
	}
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"It waves."}, "seconds": {"2"}}), 400, "LTX takes only two pictures")
	a, b := all[0].ID, all[1].ID
	use := func(id int64, what, on string) {
		t.Helper()
		if rec := c.act("/sources/"+itoa(id)+"/use", url.Values{"use": {what}, "on": {on}}); rec.Code != 204 {
			t.Fatalf("use: %d %s", rec.Code, rec.Body)
		}
	}
	must(t, c.get("/"+q), 200, ">Start</span>", ">End</span>", ">&lt;Picture 3&gt;</span>")
	use(all[2].ID, "picture", "0")
	page := must(t, c.get("/"+q), 200, "/vid/", ">Start</span>", ">End</span>")
	if n := strings.Count(page, `aria-checked="true" title="The next videos`); n != 2 || strings.Contains(page, "&lt;Picture") {
		t.Errorf("%d marks", n)
	}
	if r := gen(); r.First == "" || r.Last == "" {
		t.Errorf("sent without both: %+v", r)
	}
	imgs, _ := st.Images(p.ID)
	must(t, c.get("/dlg/image/"+itoa(imgs[0].ID)+"/info"), 200, "Begins with", `data-toimage="s`+itoa(a), "Ends with", `data-toimage="s`+itoa(b))
	use(a, "picture", "0")
	if _, first, last, _ := mediaOf(st, p.ID); first == nil || last != nil || first.ID != b { // the next one moves up
		t.Errorf("%v %v", first, last)
	}
	use(b, "picture", "0")
	if r := gen(); r.First != "" || r.Last != "" {
		t.Error("sent an image without a mark")
	}
	if rec := c.act("/sources/"+itoa(a)+"/use", url.Values{"use": {"video"}, "on": {"1"}}); rec.Code != 400 {
		t.Errorf("an image used as a video: %d", rec.Code)
	}

	// An end without a start: an empty place before it. It is deleted, brought back and filled like any.
	use(b, "picture", "1")
	must(t, c.get("/parts/"+partOf(pid)+"/sources"), 200, "An empty place")
	must(t, c.act("/parts/"+partOf(pid)+"/sources", url.Values{"empty": {"1"}}), 204)
	all, _ = st.Sources(p.Part)
	empty := itoa(all[3].ID)
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"It waves."}, "seconds": {"2"}}), 400, "End is still empty")
	must(t, c.act("/sources/"+empty+"/move", url.Values{"index": {"0"}}), 204)
	must(t, c.get("/"+q+"&source="+empty), 200, ">No start</span>", ">End</span>", "data-empty", "Fill this place", `data-use="video"`, `data-use="sound"`)
	if r := gen(); r.First != "" || r.Last == "" {
		t.Error("not only an end")
	}
	undo := must(t, c.act("/sources/"+empty+"/delete"+q, nil), 200, "Source deleted.")
	_, undo, _ = strings.Cut(undo, `hx-post="/sources-undo/`)
	undo, _, _ = strings.Cut(undo, `"`)
	must(t, c.act("/sources-undo/"+undo, nil), 200)
	must(t, c.get("/parts/"+partOf(pid)+"/sources?into="+empty), 200, "Fill the empty place", `data-upload="/parts/`+partOf(pid)+`/sources?into=`+empty+`"`)
	if rec := c.sendFile("/parts/"+partOf(pid)+"/sources?stay=1&into="+empty, "head.png", pngBytes(t)); rec.Code != 204 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if all, first, last, _ := mediaOf(st, p.ID); len(all) != 4 || first == nil || first.Name != "head.png" || itoa(first.ID) != empty || last == nil || last.ID != b {
		t.Errorf("%+v", all)
	}
	must(t, c.act("/parts/"+partOf(pid)+"/sources", url.Values{"image": {itoa(imgs[0].ID)}, "into": {empty}}), 400, "not empty any more")

	// Deleting one takes the waiting videos that need it, and Undo brings both back.
	c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"It waves."}, "seconds": {"2"}, "asap": {"1"}})
	gone := must(t, c.act("/sources/"+itoa(b)+"/delete"+q, nil), 200, "Source deleted.")
	if js, _ := st.QueuedJobs(); len(js) != 0 {
		t.Errorf("%d jobs wait for a deleted image", len(js))
	}
	k := strings.Index(gone, `hx-post="/sources-undo/`) + len(`hx-post="/sources-undo/`)
	token := gone[k : k+strings.IndexByte(gone[k:], '"')]
	if rec := c.get("/undo/" + token + "/0"); rec.Code != 200 {
		t.Errorf("no thumbnail in the notice: %d", rec.Code)
	}
	must(t, c.act("/sources-undo/"+token, nil), 200)
	if js, _ := st.QueuedJobs(); len(js) != 1 {
		t.Errorf("%d jobs after Undo", len(js))
	}
	if _, _, last, _ := mediaOf(st, p.ID); last == nil || last.ID != b {
		t.Errorf("after Undo it ends with %v", last)
	}
	if cp, err := st.CopyPrompt(p.ID); err != nil {
		t.Error(err)
	} else if all, _, last, _ := mediaOf(st, cp.ID); len(all) != 4 || last == nil || last.ID != all[2].ID {
		t.Errorf("the copy has %d, ends with %v", len(all), last)
	}
	// The tile and the stage show what was made, not what it started from.
	if ps, _ := st.Prompts(f.ID); slices.ContainsFunc(all, func(i store.Source) bool { return i.UUID == ps[0].Thumb }) {
		t.Error("the tile shows a start image")
	}
}

// "New prompt from this" in a chat makes videos too, as soon as there is a model preset for them.
func TestVideoFromChat(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "Possums")
	must(t, c.act("/chats", url.Values{"text": {"A video"}, "personality": {"video"}}), 204)
	fake.answer = "Two:\n```video\nA possum runs.\n```\n```\nA possum sits.\n```\n```Image\nA possum.\n```"
	drain(s)
	// "Ask for help" beside the text goes to a new chat about it; a video prompt has only that, no Ask AI.
	vp, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(vp.ID)), 200, `hx-post="/parts/`+partOf(itoa(vp.ID))+`/ai/discuss"`, ">Ask for help<")
	// Without a text only he is marked, with one it is what the chat begins with.
	must(t, c.act("/parts/"+partOf(itoa(vp.ID))+"/ai/discuss", url.Values{"text": {""}}), 204)
	if body := must(t, c.get("/?chats&about="+partOf(itoa(vp.ID))), 200, `personality=video" hx-boost="true" class="vcard best" autofocus>`); strings.Contains(body, "About your prompt") {
		t.Error("there is nothing to show")
	}
	must(t, c.act("/parts/"+partOf(itoa(vp.ID))+"/ai/discuss", url.Values{"text": {"A possum drives."}}), 204)
	must(t, c.get("/?chats&about="+partOf(itoa(vp.ID))), 200, "About your prompt", "A possum drives.</div>", `value="video" class="vcard best" autofocus`)
	must(t, c.act("/chats", url.Values{"about": {partOf(itoa(vp.ID))}, "personality": {"video"}}), 204)
	talks, _ := st.Chats()
	must(t, c.get("/?chat="+itoa(talks[0].ID)), 200, "<code>A possum drives.</code>", "Talking to: Video guy")
	_ = st.DeleteChat(talks[0].ID)
	ip, _ := st.CreatePromptFor(f.ID, store.MediaImage)
	must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(ip.ID)), 200, `class="aiask"`, ">Ask for help<")
	ep, _ := st.CreateEmptyPrompt(f.ID)
	_, _ = st.AddSource(ep.Part, pngBytes(t), "a.png", 0, store.Lineage{})
	if body := must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(ep.ID)), 200, `class="aiask"`); !strings.Contains(body, `id="helpbtn" hidden`) {
		t.Error("the text of an edit does not describe a picture")
	}
	_ = st.DeletePrompt(ep.ID)
	_ = st.DeletePrompt(vp.ID)
	_ = st.DeletePrompt(ip.ID)
	list, _ := st.Chats()
	ms, _ := st.ChatMessages(list[0].ID)
	chat, msg := itoa(list[0].ID), itoa(ms[1].ID)
	body := must(t, c.get("/?chat="+chat), 200, `data-newfrom aria-expanded`, `data-nfset="image"`)
	if strings.Contains(body, "data-nfkind") || strings.Contains(body, `data-nfset="video"`) {
		t.Error("nothing here can make a video")
	}
	s.cfg().Presets["LTX"] = config.Preset{Model: "ltx", Media: config.Video}
	s.cfg().SetDefault(config.Video, "LTX")
	must(t, c.get("/?chat="+chat), 200, `data-nfkind="video"`, `data-nfset="video" data-default="LTX"`, `<select data-nfsize="landscape"`, `data-nfsecs="8"`)

	v := url.Values{"folder": {itoa(f.ID)}, "text": {"A possum runs."}, "message": {msg}, "block": {"0"}, "media": {"video"},
		"size": {"640x640"}, "seconds": {"21"}, "preset": {"LTX"}, "generate": {"1"}}
	must(t, c.act("/prompts", v), 400, "1 to 20 seconds")
	if ps, _ := st.Prompts(f.ID); len(ps) != 0 {
		t.Error("a prompt was made for a video that cannot be")
	}
	v.Set("seconds", "2")
	must(t, c.act("/prompts", v), 200)
	made := "/col/chatmade?chat=" + chat + "&message=" + msg + "&block=0"
	must(t, c.get(made), 200, "no video yet", "1 waiting")
	drain(s)
	must(t, c.get(made), 200, "1 video<", "playmark", "data-madepic")
	ps, _ := st.Prompts(f.ID)
	if r, _ := st.LatestRevision(ps[0].Part); !ps[0].Video() || r.Text != "A possum runs." || r.Number != 1 {
		t.Errorf("%+v %+v", ps[0], r)
	}
	v.Set("generate", "")
	if rec := c.act("/prompts", v); !strings.Contains(rec.Header().Get("HX-Redirect"), "prompt=") {
		t.Errorf("open: %d %v", rec.Code, rec.Header())
	}

	// A video can begin with an image made from the same chat; a video is not offered.
	starts := "/col/chatstarts?chat=" + chat
	must(t, c.get(starts), 200, "No image in this chat yet")
	must(t, c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "text": {"A possum."}, "message": {msg}, "block": {"2"}, "media": {"image"}, "generate": {"1"}}), 200)
	drain(s)
	ps, _ = st.Prompts(f.ID)
	imgs, _ := st.Images(ps[len(ps)-1].ID)
	if len(imgs) != 1 {
		t.Fatal(imgs)
	}
	if body := must(t, c.get(starts), 200, `data-nfstart="`+itoa(imgs[0].ID)+`" data-size="`); strings.Count(body, "data-nfstart") != 1 {
		t.Error(body)
	}
	v.Set("generate", "1")
	v.Set("start", "99999")
	if rec := c.act("/prompts", v); rec.Code < 400 {
		t.Error("began with an image that is gone")
	}
	if now, _ := st.Prompts(f.ID); len(now) != len(ps) {
		t.Error("a prompt is left over")
	}
	v.Set("start", itoa(imgs[0].ID))
	must(t, c.act("/prompts", v), 200)
	drain(s)
	ps, _ = st.Prompts(f.ID)
	last := ps[len(ps)-1]
	if all, first, _, _ := mediaOf(st, last.ID); len(all) != 1 || first == nil || last.Images == 0 {
		t.Errorf("%+v begins with %v", last, first)
	}

	// Or go on from a video of the chat, with a frame of it that the browser sends.
	imgs, _ = st.Images(last.ID)
	film := imgs[slices.IndexFunc(imgs, store.Image.Video)]
	must(t, c.get(starts), 200, `data-nfvideo="`+itoa(film.ID)+`" data-size="`+film.Size+`" data-folder="`+itoa(f.ID)+`"`)
	if body := must(t, c.get("/images/"+itoa(film.ID)+"/continue?frame"), 200, "/vid/"+film.UUID, `value="44"`); strings.Contains(body, "New prompt") {
		t.Error("more than the frame")
	}
	send := func(video, frame string, picture bool) *httptest.ResponseRecorder {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		if picture {
			w, _ := m.CreateFormFile("file", "frame.png")
			w.Write(sized(t, 640, 640))
		}
		v.Del("start")
		for k := range v {
			m.WriteField(k, v.Get(k))
		}
		m.WriteField("video", video)
		m.WriteField("frame", frame)
		m.Close()
		req := httptest.NewRequest("POST", "/prompts", &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		return c.upload(req)
	}
	must(t, send(itoa(film.ID), "40", false), 400, "frame is missing")
	must(t, send(itoa(film.ID), "50", true), 400, "no such frame")
	if now, _ := st.Prompts(f.ID); len(now) != len(ps) {
		t.Error("a prompt is left over")
	}
	must(t, send(itoa(film.ID), "40", true), 200)
	drain(s)
	ps, _ = st.Prompts(f.ID)
	next := ps[len(ps)-1]
	begin := first(mediaOf(st, next.ID))
	if begin == nil || begin.Lineage.Origin.Drip != film.ID || begin.Use.Frame != 40 || next.Images == 0 {
		t.Errorf("%+v begins with %+v", next, begin)
	}
}

// "Continue this video": its last frame, sent by the browser, is what the next ones begin with.
func TestContinueVideo(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "ltx", Media: config.Video}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	other, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	gen := func(v url.Values) {
		t.Helper()
		v.Set("text", "It waves.")
		v.Set("seconds", "2")
		must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, v), 200)
		drain(s)
	}
	if rec := c.sendFile("/parts/"+partOf(pid)+"/sources", "a.png", pngBytes(t)); rec.Code >= 400 {
		t.Fatal(rec.Body)
	}
	gen(url.Values{})
	imgs, _ := st.Images(p.ID)
	var film store.Image
	for _, i := range imgs {
		if i.Video() {
			film = i
		}
	}
	must(t, c.get("/"+q+"&image="+itoa(film.ID)), 200, `hx-get="/images/`+itoa(film.ID)+`/continue?`)
	path := "/images/" + itoa(film.ID) + "/continue"
	must(t, c.get(path), 200, "<b>New prompt</b>", "<b>This prompt</b>")
	var next store.PromptSummary
	for range 2 { // the second time it is the same prompt
		rec := c.act(path, nil)
		ps, _ := st.Prompts(f.ID)
		if len(ps) != 3 || ps[0].ID != p.ID || ps[2].ID != other.ID {
			t.Fatalf("%d %s: %+v", rec.Code, rec.Body, ps)
		}
		next = ps[1]
		if to := rec.Header().Get("HX-Redirect"); !strings.Contains(to, "prompt="+itoa(next.ID)) || !strings.Contains(to, "source=") {
			t.Errorf("goes to %q", to)
		}
	}
	must(t, c.get(path), 200, "Open its new prompt", "prompt="+itoa(next.ID), "<b>New prompt</b>", "<b>This prompt</b>")
	all, begin, _, _ := mediaOf(st, next.ID)
	if len(all) != 1 || begin == nil || !begin.Video() || begin.Use.Frame != 44 || begin.Clip.Frames != 49 || begin.Lineage.Origin.Drip != film.ID || !next.Video() || next.PresetName.String != "ltx" || next.Revisions != 0 {
		t.Fatalf("%+v %+v", next, all)
	}
	if all, _, _, _ := mediaOf(st, p.ID); len(all) != 1 {
		t.Error("the prompt of the video was changed")
	}
	pid = itoa(next.ID)
	q = "?folder=" + itoa(f.ID) + "&prompt=" + pid
	sid := itoa(begin.ID)

	// The browser makes the picture of the frame; until then there is nothing to begin with.
	must(t, c.get("/"+q+"&source="+sid), 200, `data-needframe="44" data-clip="/vid/`+begin.UUID+`"`, `<option value="2" selected>`, "It waves.</textarea>", `id="clip-`+begin.UUID+`-`, "Frame 44 of 49")
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"x"}, "seconds": {"2"}}), 400, "still reading the frame")
	send := func(frame string, w int) *httptest.ResponseRecorder {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		fw, _ := m.CreateFormFile("file", "frame.png")
		fw.Write(sized(t, w, 448))
		m.WriteField("frame", frame)
		m.Close()
		req := httptest.NewRequest("POST", "/sources/"+sid+"/frame", &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		return c.upload(req)
	}
	for _, no := range []string{"0", "50", "x"} {
		must(t, send(no, 704), 400, "no such frame")
	}
	must(t, send("44", 704), 204)
	if body := must(t, c.get("/"+q), 200); strings.Contains(body, "data-needframe") {
		t.Error("the frame is still wanted")
	}
	must(t, c.get("/img/"+begin.UUID), 200)
	must(t, c.get("/vid/"+begin.UUID), 200)
	file := func(n int) string { return filepath.Join(st.Dir, filepath.FromSlash(store.FrameFile(begin.File, n))) }
	there := func(n int) bool { _, err := os.Stat(file(n)); return err == nil }
	gen(url.Values{})
	if r := fake.films[len(fake.films)-1]; r.First == "" || r.First == fake.films[0].First || r.Last != "" {
		t.Error("it does not begin with the frame")
	}

	// Another frame. The picture of one that was used stays, one only tried goes; a waiting video keeps its own.
	must(t, send("30", 640), 204)
	must(t, send("20", 576), 204)
	if !there(44) || there(30) || !there(20) {
		t.Error("the wrong pictures of frames are kept")
	}
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"It waves."}, "seconds": {"2"}}), 200)
	must(t, send("10", 512), 204)
	drain(s)
	want, _ := os.ReadFile(file(20))
	if r := fake.films[len(fake.films)-1]; r.First != base64.StdEncoding.EncodeToString(want) {
		t.Error("the waiting video did not begin with the frame that was chosen then")
	}
	made, _ := st.Images(next.ID)
	for i, n := range []string{"20", "44"} {
		must(t, c.get("/dlg/image/"+itoa(made[i].ID)+"/info"), 200, "Begins with", ", frame "+n)
		if from, err := st.OriginOf(made[i]); err != nil || strconv.Itoa(from.From.At) != n {
			t.Errorf("%+v %v", from, err)
		}
	}
	must(t, c.get("/sources/"+sid+"/info"), 200, "Frame used", "10 of 49", "Copy of")

	// A copy of the prompt has its own files. Deleted, all of them go, and Undo brings them back.
	cp, err := st.CopyPrompt(next.ID)
	if err != nil {
		t.Fatal(err)
	}
	if all, x, _, _ := mediaOf(st, cp.ID); len(all) != 1 || !st.HasFrame(*x) || x.Use.Frame != 10 || x.UUID == begin.UUID {
		t.Errorf("%+v", all)
	} else if id, at := x.OriginOf().Frame(); id != film.ID || at != 10 {
		t.Errorf("goes on from #%d at %d", id, at)
	}
	d, err := st.DeleteSource(begin.ID)
	if err != nil || there(10) || there(44) {
		t.Fatal(err)
	}
	if err := st.UndoSource(d); err != nil || !there(10) || !there(44) {
		t.Fatal(err)
	}
	if err := st.DeletePrompt(cp.ID); err != nil {
		t.Fatal(err)
	}

	// Or in the same prompt, once however often. An edit can use a frame too.
	for range 2 {
		must(t, c.act(path, url.Values{"here": {"1"}}), 204)
		if all, x, _, _ := mediaOf(st, p.ID); len(all) != 2 || x == nil || !x.Video() || x.Lineage.Origin.Drip != film.ID {
			t.Fatalf("%+v", all)
		}
	}

	// Dragged there it comes again, for another frame: one to begin and one to end with.
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/sources", url.Values{"image": {itoa(film.ID)}, "stay": {"1"}}), 204)
	if all, x, _, _ := mediaOf(st, p.ID); len(all) != 3 || !all[2].Video() || x == nil || x.ID != all[1].ID || all[1].UUID == all[2].UUID {
		t.Errorf("%+v", all)
	}

	// The history as a film: which video goes on from which frame.
	must(t, c.get("/"+q), 200, `data-show="-1"`, ` data-film="/vid/`, ` data-of="`+itoa(film.ID)+`" data-at="44"`)
}

func first(_ store.Sources, first, _ *store.Source, _ error) *store.Source { return first }

// mediaOf gives the source media of a prompt, and which the next videos begin and end with.
func mediaOf(st *store.Store, promptID int64) (all store.Sources, first, last *store.Source, err error) {
	all, err = st.Sources(partID(promptID))
	return all, all.First(), all.Last(), err
}

// A model that follows pictures gets all start images in the order of their numbers.
func TestVideoFollowsPictures(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"fast": {Model: "x/FastH3-Omni-8bit", Media: config.Video}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	pid, q := itoa(p.ID), "?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)
	make := func() {
		t.Helper()
		must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"<Picture 2> eats <Picture 1>."}, "seconds": {"5"}, "asap": {"1"}}), 200)
	}
	for range 3 {
		if _, err := st.AddSource(p.Part, pngBytes(t), "a.png", 0, store.Lineage{}); err != nil {
			t.Fatal(err)
		}
	}
	all, _, _, _ := mediaOf(st, p.ID)
	make()
	drain(s)
	if r := fake.films[0]; len(r.Refs) != 3 || r.First != "" || r.Prompt != "<Picture 2> eats <Picture 1>." || r.Frames != 124 {
		t.Errorf("%d pictures, %d frames", len(r.Refs), r.Frames)
	}
	imgs, _ := st.Images(p.ID)
	must(t, c.get("/dlg/image/"+itoa(imgs[0].ID)+"/info"), 200, "Picture 1", `data-toimage="s`+itoa(all[0].ID), "Picture 3", `data-toimage="s`+itoa(all[2].ID))
	page := must(t, c.get("/"+q), 200)
	for i, img := range all { // read forward, each with its number
		at := strings.Index(page, `data-image="s`+itoa(img.ID)+`"`)
		if at < 0 || !strings.Contains(page[at:min(at+900, len(page))], "&lt;Picture "+strconv.Itoa(i+1)+"&gt;</span>") {
			t.Errorf("no number %d", i+1)
		}
	}
	must(t, c.act("/sources/"+itoa(all[0].ID)+"/use", url.Values{"use": {"picture"}, "on": {"0"}}), 204) // the others move up
	page = must(t, c.get("/"+q+"&source="+itoa(all[1].ID)), 200, "<span>&lt;Picture 1&gt;</span>")
	if n := strings.Count(page, `class="cnum"`); n != 2 || !strings.Contains(page, ">&lt;Picture 2&gt;</span>") || strings.Contains(page, ">Start<") {
		t.Errorf("%d numbers", n)
	}
	make()
	drain(s)
	if r := fake.films[1]; len(r.Refs) != 2 {
		t.Errorf("%d pictures with one switched off", len(r.Refs))
	}
	make()
	if d, err := st.DeleteSource(all[1].ID); err != nil || len(d.Waiting) != 1 {
		t.Errorf("deleting the second leaves its video waiting: %v", err)
	}
}

// The video prompts to choose from begin with the one seen last.
func TestLastVideoPrompts(t *testing.T) {
	_, st, _ := settingsServer(t)
	f, _ := st.CreateFolder(0, "F")
	a, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	v, _ := st.AddRevision(a.Part, "it runs", "edit", "")
	img := store.Image{PromptID: a.ID, RevisionID: v.ID, Request: []byte(`{}`), Size: "16x16"}
	if err := st.AddImage(&img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Millisecond)
	b, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	first := func() int64 {
		ps, err := st.LastVideoPrompts(5)
		if err != nil || len(ps) != 2 {
			t.Fatal(ps, err)
		}
		return ps[0].ID
	}
	if first() != b.ID {
		t.Error("not the one changed last")
	}
	time.Sleep(3 * time.Millisecond)
	if err := st.MarkViewed(img.ID); err != nil {
		t.Fatal(err)
	}
	if first() != a.ID {
		t.Error("not the one seen last")
	}
}

// Select: many images at once, in the order of the picks, into a new video prompt or one that is there.
func TestVideoFromMany(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"ltx": {Model: "ltx", Media: config.Video}}
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	v, _ := st.AddRevision(p.Part, "a possum", "edit", "")
	var ids []string
	for range 3 {
		img := store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "a possum", Request: []byte(`{}`), PresetName: "img", Size: "16x16"}
		if err := st.AddImage(&img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, itoa(img.ID))
	}
	must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)), 200, `data-selact="/start-video"`)
	must(t, c.get("/start-video?id="+ids[2]+"&id="+ids[0]), 200, "Make a video from these 2 images", `name="id" value="`+ids[2]+`"`)
	must(t, c.act("/start-video", url.Values{"folder": {itoa(f.ID)}, "id": {ids[2], ids[0]}}), 204)
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 2 || !ps[1].Video() {
		t.Fatalf("prompts %+v", ps)
	}
	film := ps[1].ID
	all, first, _, err := mediaOf(st, film)
	if err != nil || len(all) != 2 || first == nil || first.ID != all[0].ID || itoa(all[0].Lineage.Origin.Drip) != ids[2] {
		t.Fatalf("start images %+v %v %v", all, first, err)
	}
	a, _ := st.CreateArchive(f.ID, "A")
	x, _ := st.AddArchiveFile(a.ID, pngBytes(t), "x", 0)
	y, _ := st.AddArchiveFile(a.ID, pngBytes(t), "y", 0)
	must(t, c.get("/?folder="+itoa(f.ID)+"&archive="+itoa(a.ID)), 200, `data-selact="/start-video"`, "data-select ")
	must(t, c.get("/start-video?file="+itoa(x.ID)+"&file="+itoa(y.ID)), 200, "add them to a video prompt", `name="prompt" value="`+itoa(film)+`"`)
	must(t, c.act("/start-video", url.Values{"prompt": {itoa(film)}, "file": {itoa(y.ID), itoa(x.ID)}}), 204)
	revs, _ := st.Prompts(f.ID)
	if all, _, _, _ := mediaOf(st, film); len(all) != 4 || len(all.Used()) != 1 || len(revs) != 2 { // it begins with the first
		t.Errorf("after adding %d images, %d prompts", len(all), len(revs))
	}
	// An image is made from them the same way, with all marked "Use".
	must(t, c.get("/start-image?file="+itoa(y.ID)+"&file="+itoa(x.ID)), 200, "Make an image from these 2", `hx-post="/start-image"`)
	must(t, c.act("/start-image", url.Values{"folder": {itoa(f.ID)}, "file": {itoa(y.ID), itoa(x.ID)}}), 204)
	made, _ := st.Prompts(f.ID)
	image := made[len(made)-1]
	if srcs, _ := st.Sources(image.Part); image.Media != store.MediaImage || len(srcs) != 2 || srcs[0].Lineage.Item != y.ID || !srcs[0].Used() || !srcs[1].Used() {
		t.Errorf("%s %+v", image.Media, srcs)
	}
	for _, on := range []string{"0", "1"} {
		must(t, c.act("/parts/"+partOf(itoa(image.ID))+"/sources/use", url.Values{"on": {on}}), 204)
		if srcs, _ := st.Sources(image.Part); srcs[0].Used() != (on == "1") || srcs[1].Used() != (on == "1") {
			t.Errorf("all %s: %+v", on, srcs)
		}
	}
	must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(image.ID)), 200, `title="Use all of them" disabled>All`, ">None</button>")
	if rec := c.act("/start-video", url.Values{"prompt": {itoa(p.ID)}, "id": {ids[0]}}); rec.Code < 400 {
		t.Errorf("into an image prompt: %d", rec.Code)
	}
	if rec := c.act("/start-video", url.Values{"folder": {itoa(f.ID)}}); rec.Code < 400 {
		t.Errorf("from nothing: %d", rec.Code)
	}
}

// Who asks a mate for help with the text of a video that begins with an image: he is told, as he cannot see it.
func TestOpeningTellsOfStartImage(t *testing.T) {
	s, st, _ := settingsServer(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	st.SaveDraft(p.Part, "It waves.")
	const hint = "begins with your picture"
	if a, err := s.talkAbout(p.Part); err != nil || strings.Contains(a.opening("video"), hint) {
		t.Errorf("without an image: %+v %v", a, err)
	}
	if _, err := st.AddSource(p.Part, pngBytes(t), "a.png", 0, store.Lineage{}); err != nil {
		t.Fatal(err)
	}
	if a, err := s.talkAbout(p.Part); err != nil || !strings.Contains(a.opening("video"), hint) {
		t.Errorf("with one: %+v %v", a, err)
	}
}

// LoRAs of a video model preset: always on, optional, with another strength, and what is kept of them.
func TestVideoLoRAs(t *testing.T) {
	s, st, c := settingsServer(t)
	if err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error {
			n.Endpoint = "http://mlx"
			n.Presets = map[string]config.Preset{"default": {Model: "qwen"}, "LTX": {Media: config.Video, Model: "ltx"}, "Plain": {Media: config.Video, Model: "MiniMax-H3-FL2VA"}}
			n.SetDefault(config.Video, "LTX")
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	s.cfg().Web.Listen = "" // read again from the file
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	rec := c.act("/settings/preset", url.Values{"old": {"LTX"}, "name": {"LTX"}, "model": {"ltx"},
		"lora": {"/l/dolly.safetensors", "/l/fur.safetensors"}, "scale": {"0.8", "1"}, "luse": {"on", "optional"}, "note": {"", "possums"}})
	if p := s.cfg().Presets["LTX"]; rec.Code != 200 || p.Media != config.Video || len(p.LoRAs) != 2 || p.LoRAs[0].Scale != 0.8 || !p.LoRAs[1].Optional {
		t.Fatalf("saved %d %+v", rec.Code, p)
	}
	s.cfg().Web.Listen = ""
	must(t, c.get("/?settings=preset&preset=LTX"), 200, "/l/fur.safetensors", "for every video", "+ Add LoRA")

	f, _ := st.CreateFolder(0, "F")
	c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "media": {"video"}})
	ps, _ := st.Prompts(f.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(ps[0].ID)
	page := must(t, c.get("/"+q), 200, `id="advrow"`, "Settings of the next videos", `value="/l/dolly.safetensors" checked`, "possums")
	for _, no := range []string{`name="steps"`, `name="guidance"`, `name="negative"`} {
		if strings.Contains(page, no) {
			t.Errorf("a video prompt has %s", no)
		}
	}
	gen := func(v url.Values) {
		t.Helper()
		v.Set("text", "A possum climbs a fence.")
		v.Set("size", "448x704")
		v.Set("seconds", "2")
		if rec := c.act("/parts/"+partOf(itoa(ps[0].ID))+"/generate"+q, v); rec.Code != 200 {
			t.Fatalf("generate: %d %s", rec.Code, rec.Body)
		}
		drain(s)
	}
	gen(url.Values{})
	gen(url.Values{"lonset": {"1"}, "lon": {"/l/fur.safetensors"}, "lora": {"/l/dolly.safetensors", "/l/fur.safetensors"}, "scale": {"", "0.5"}})
	if len(fake.films) != 2 {
		t.Fatalf("requests %+v", fake.films)
	}
	for i, want := range []struct {
		path  string
		scale float64
	}{{"/l/dolly.safetensors", 0.8}, {"/l/fur.safetensors", 0.5}} {
		if r := fake.films[i]; !slices.Equal(r.LoRAPaths, []string{want.path}) || !slices.Equal(r.LoRAScales, []float64{want.scale}) {
			t.Errorf("sent %+v", r)
		}
	}
	imgs, _ := st.Images(ps[0].ID)
	i := slices.IndexFunc(imgs, func(v store.Image) bool {
		return len(v.LoRAs) == 1 && v.LoRAs[0] == store.LoRA{Path: "/l/fur.safetensors", Scale: 0.5}
	})
	if len(imgs) != 2 || i < 0 || !strings.Contains(string(imgs[i].Request), `"lora_paths":["/l/fur.safetensors"]`) {
		t.Fatalf("stored %+v", imgs)
	}
	must(t, c.get("/"+q+"&image="+itoa(imgs[i].ID)), 200, "LoRA ×0.5</span>")
	must(t, c.get("/dlg/image/"+itoa(imgs[i].ID)+"/info"), 200, "fur")

	// Another model preset brings its own fields, or takes them away.
	for name, has := range map[string]bool{"Plain": false, "LTX": true} {
		rec := c.act("/prompts/"+itoa(ps[0].ID)+"/preset"+q, url.Values{"preset": {name}})
		if body := rec.Body.String(); !strings.Contains(body, `id="runadv"`) || strings.Contains(body, `id="advrow"`) != has {
			t.Errorf("%s: %d %s", name, rec.Code, body)
		}
	}
}

// The mode of LTX: from the model preset, or another for the next videos.
func TestVideoMode(t *testing.T) {
	s, st, c := settingsServer(t)
	if err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error {
			n.Endpoint = "http://mlx"
			n.Presets = map[string]config.Preset{"LTX": {Media: config.Video, Model: "ltx"}, "H3": {Media: config.Video, Model: "MiniMax-H3-FL2VA"}}
			n.SetDefault(config.Video, "LTX")
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	s.cfg().Web.Listen = "" // read again from the file
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "media": {"video"}})
	ps, _ := st.Prompts(f.ID)
	pid := itoa(ps[0].ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	n := 0
	gen := func(mode, preset, pipeline string, stg float64) {
		t.Helper()
		rec := c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"A possum climbs a fence."}, "size": {"448x704"}, "seconds": {"2"}, "mode": {mode}, "preset": {preset}})
		if rec.Code != 200 {
			t.Fatalf("generate: %d %s", rec.Code, rec.Body)
		}
		drain(s)
		if n++; len(fake.films) != n {
			t.Fatalf("%d requests of %d", len(fake.films), n)
		}
		if r := fake.films[n-1]; r.Pipeline != pipeline || r.STG != stg {
			t.Errorf("mode %q: sent %q, STG %v", mode, r.Pipeline, r.STG)
		}
	}
	save := func(v url.Values) config.Preset {
		t.Helper()
		if rec := c.act("/settings/preset", v); rec.Code != 200 {
			t.Fatalf("save: %d", rec.Code)
		}
		s.cfg().Web.Listen = ""
		return s.cfg().Presets[v.Get("name")]
	}

	must(t, c.get("/"+q), 200, `<option value="one_stage" selected>`)
	gen("", "LTX", "", 0)
	gen("one_stage", "LTX", "", 0)
	gen("two_stage", "LTX", "two_stage", 1)
	imgs, _ := st.Images(ps[0].ID)
	at := slices.IndexFunc(imgs, func(v store.Image) bool { return mlx.VideoPipeline(v.Request) == "two_stage" })
	if at < 0 {
		t.Fatal("the mode is not recorded")
	}
	must(t, c.get("/"+q+"&image="+itoa(imgs[at].ID)), 200, "<span>2-stage</span>")
	must(t, c.get("/dlg/image/"+itoa(imgs[at].ID)+"/info"), 200, "Mode", "2-stage")

	if p := save(url.Values{"old": {"LTX"}, "name": {"LTX"}, "model": {"ltx"}, "mode": {"two_stage_hq"}}); p.Mode != config.TwoStageHQ {
		t.Fatalf("saved %+v", p)
	}
	must(t, c.get("/?settings=preset&preset=LTX"), 200, `<option value="two_stage_hq" selected>`)
	must(t, c.get("/"+q), 200, `data-own="two_stage_hq"`)
	gen("two_stage_hq", "LTX", "two_stage_hq", 0)
	gen("one_stage", "LTX", "", 0)
	if rec := c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"A possum."}, "mode": {"three_stage"}}); rec.Code != 400 {
		t.Errorf("unknown mode: %d", rec.Code)
	}
	if rec := c.act("/settings/preset/new"+q, url.Values{"copy": {"LTX"}, "name": {"Draft"}, "mode": {"one_stage"}}); rec.Code >= 300 || s.cfg().Presets["Draft"].Mode != "" {
		t.Errorf("copy: %d %+v", rec.Code, s.cfg().Presets["Draft"])
	}
	s.cfg().Web.Listen = ""

	// MiniMax has none.
	if page := must(t, c.get("/?settings=preset&preset=H3"), 200); strings.Contains(page, `name="mode"`) {
		t.Error("MiniMax has a mode")
	}
	if rec := c.act("/prompts/"+pid+"/preset"+q, url.Values{"preset": {"H3"}}); strings.Contains(rec.Body.String(), `name="mode"`) {
		t.Error("a mode for MiniMax above Generate")
	}
	gen("two_stage", "H3", "", 0)
	if p := save(url.Values{"old": {"LTX"}, "name": {"LTX"}, "model": {"MiniMax-H3-FL2VA"}}); p.Mode != config.TwoStageHQ {
		t.Errorf("the mode got lost: %+v", p)
	}
}

// How big MiniMax sees the start images it follows. No other model is told.
func TestVideoDetail(t *testing.T) {
	s, st, c := settingsServer(t)
	if err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error {
			n.Endpoint = "http://mlx"
			n.Presets = map[string]config.Preset{"LTX": {Media: config.Video, Model: "ltx"}, "Fast": {Media: config.Video, Model: "FastH3-Omni"}}
			n.SetDefault(config.Video, "Fast")
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	s.cfg().Web.Listen = "" // read again from the file
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	c.act("/prompts", url.Values{"folder": {itoa(f.ID)}, "media": {"video"}})
	ps, _ := st.Prompts(f.ID)
	if _, err := st.AddSource(ps[0].Part, pngBytes(t), "a file", 0, store.Lineage{}); err != nil {
		t.Fatal(err)
	}
	pid := itoa(ps[0].ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	n := 0
	gen := func(detail, preset, want string) {
		t.Helper()
		rec := c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"<Picture 1> climbs a fence."}, "size": {"448x704"}, "seconds": {"2"}, "detail": {detail}, "preset": {preset}})
		if rec.Code != 200 {
			t.Fatalf("generate: %d %s", rec.Code, rec.Body)
		}
		drain(s)
		if n++; len(fake.films) != n {
			t.Fatalf("%d requests of %d", len(fake.films), n)
		}
		if r := fake.films[n-1]; r.RefSize != want {
			t.Errorf("%s %q: sent %q", preset, detail, r.RefSize)
		}
	}
	if page := must(t, c.get("/"+q), 200, `<option value="match" selected>`); strings.Contains(page, `name="mode"`) {
		t.Error("a mode for MiniMax")
	}
	gen("match", "Fast", "")
	gen("max", "Fast", "max")
	imgs, _ := st.Images(ps[0].ID)
	at := slices.IndexFunc(imgs, func(v store.Image) bool { return mlx.VideoRefSize(v.Request) == "max" })
	if at < 0 {
		t.Fatal("the detail is not recorded")
	}
	must(t, c.get("/"+q+"&image="+itoa(imgs[at].ID)), 200, "<span>maximum detail</span>")
	must(t, c.get("/dlg/image/"+itoa(imgs[at].ID)+"/info"), 200, "Maximum detail")
	if rec := c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"x"}, "detail": {"huge"}}); rec.Code != 400 {
		t.Errorf("unknown detail: %d", rec.Code)
	}
	if rec := c.act("/settings/preset", url.Values{"old": {"Fast"}, "name": {"Fast"}, "model": {"FastH3-Omni"}, "detail": {"max"}}); rec.Code != 200 || s.cfg().Presets["Fast"].Detail != "max" {
		t.Fatalf("saved %d %+v", rec.Code, s.cfg().Presets["Fast"])
	}
	s.cfg().Web.Listen = ""
	must(t, c.get("/?settings=preset&preset=Fast"), 200, `<option value="max" selected>`)
	must(t, c.get("/"+q), 200, `data-own="max"`)
	gen("max", "Fast", "max")
	gen("match", "Fast", "")
	gen("max", "LTX", "")
	if page := must(t, c.get("/?settings=preset&preset=LTX"), 200); strings.Contains(page, `name="detail"`) {
		t.Error("LTX has the detail")
	}
}

// The family is set by itself and can be changed: an LTX that says it is a MiniMax gets all that belongs to that.
func TestFamily(t *testing.T) {
	s, st, c := settingsServer(t)
	video := config.Preset{Model: "x/LTX-2.5", Media: config.Video}
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error { n.Presets = map[string]config.Preset{"film": video}; return nil })
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	page := "/?settings=preset&preset=film"
	if body := must(t, c.get(page), 200, `<option value="ltx" selected>LTX</option>`, `name="mode"`); strings.Contains(body, "Qwen-Image</option>") {
		t.Error("families for images")
	}
	must(t, c.get("/dlg/preset/loranames?old=film&model=x/FastH3"), 200, `id="setfamily" name="family" hx-swap-oob="true"`, `<option value="fast-h3" selected>`)
	save := func(family string) url.Values {
		return url.Values{"old": {"film"}, "name": {"film"}, "model": {"x/LTX-2.5"}, "family": {family}}
	}
	must(t, c.act("/settings/preset", save("qwen-image")), 200, "Unknown family")
	must(t, c.act("/settings/preset", save("ltx")), 200, "Saved.")
	if p := s.cfg().Presets["film"]; p.Family != "" {
		t.Errorf("a guess is stored: %+v", p)
	}
	must(t, c.act("/settings/preset", save("minimax-ref2va")), 200, "Saved.", `<option value="minimax-ref2va" selected>`, `name="detail"`)

	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	if err := st.SetPromptPreset(p.ID, "film"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddSource(p.Part, pngBytes(t), "a.png", 0, store.Lineage{}); err != nil {
		t.Fatal(err)
	}
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.get("/"+q), 200, `class="cnum"`, `data-use="picture"`)
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"text": {"x"}, "seconds": {"5"}}), 200)
	drain(s)
	if r := fake.films[0]; len(r.Refs) != 1 || r.First != "" || r.Frames != 124 || r.Model != "x/LTX-2.5" {
		t.Errorf("%d pictures, %d frames, %s", len(r.Refs), r.Frames, r.Model)
	}
	// Back to what it is: the old video still tells what was sent.
	must(t, c.act("/settings/preset", save("ltx")), 200, "Saved.")
	ims, _ := st.Images(p.ID)
	must(t, c.get("/dlg/image/"+itoa(ims[0].ID)+"/info"), 200, "Source detail", "Picture 1")
}

// A video among the source media is followed whole or as a picture of one frame, each with numbers of its own.
func TestVideoFollowsVideo(t *testing.T) {
	s, st, c := settingsServer(t)
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error {
			n.Presets = map[string]config.Preset{"ltx": {Model: "x/LTX-2.5", Media: config.Video}, "refs": {Model: "x/LTX-2.5", Media: config.Video, Family: config.MiniMaxRefs}}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	if err := st.SetPromptPreset(p.ID, "ltx"); err != nil {
		t.Fatal(err)
	}
	pid, q := itoa(p.ID), "?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)
	gen := func(text string) {
		t.Helper()
		must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {text}, "seconds": {"2"}}), 200)
		drain(s)
	}
	gen("A possum eats chips.")
	imgs, _ := st.Images(p.ID)
	film := imgs[0]
	if body := must(t, c.get("/"+q+"&image="+itoa(film.ID)), 200, `id="film-`+film.UUID+`"`); strings.Contains(body, "srcpick") {
		t.Error("two sliders under a video")
	}
	var ids []string
	for range 2 {
		x, err := st.SourceFromImage(p.Part, film.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, itoa(x.ID))
	}
	pic, err := st.AddSource(p.Part, pngBytes(t), "a.png", 0, store.Lineage{})
	if err != nil {
		t.Fatal(err)
	}
	if page := must(t, c.get("/"+q+"&source="+ids[1]), 200, "Frame 44 of 49 of a video", ">Start<"); !strings.Contains(page, `data-use="video"`) {
		t.Error("the marks depend on the model")
	}
	for _, id := range ids {
		must(t, c.act("/sources/"+id+"/use", url.Values{"use": {"video"}, "on": {"1"}}), 204)
	}
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"x"}, "seconds": {"2"}}), 400, "LTX cannot follow a whole video: use it as Picture or Sound.")
	if err := st.SetPromptPreset(p.ID, "refs"); err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/"+q+"&source="+ids[1]), 200, "&lt;Video 1&gt;", "&lt;Video 2&gt;", "&lt;Picture 1&gt;", `data-use="video" data-id="`+ids[1]+`" role="checkbox" aria-checked="true"`, `data-use="picture" data-id="`+ids[1]+`" role="checkbox" aria-checked="false"`, `data-use="sound" data-id="`+ids[1]+`" role="checkbox" aria-checked="false"`)
	gen("<Video 1> goes on.")
	r := fake.films[len(fake.films)-1]
	if len(r.RefVideos) != 2 || len(r.Refs) != 1 || r.First != "" || r.Frames != 56 || len(r.RefVideos[0].Frames) != 39 {
		t.Fatalf("%d videos, %d pictures, %d frames", len(r.RefVideos), len(r.Refs), r.Frames)
	}
	imgs, _ = st.Images(p.ID)
	made := imgs[0]
	if !strings.Contains(string(made.Request), `"ref_videos":[{"source_id":`+ids[0]+`},{"source_id":`+ids[1]+`}]`) || len(made.Request) > 500 {
		t.Errorf("recorded %s", made.Request)
	}
	if o := made.Lineage.Origin; made.SourceID.Int64 != pic.ID || o == nil || o.Drip != pic.ID || len(made.Lineage.With) != 2 || made.Lineage.With[0].As != store.MediaVideo {
		t.Errorf("%+v %+v", made.SourceID, made.Lineage)
	}
	must(t, c.get("/dlg/image/"+itoa(made.ID)+"/info"), 200, "Picture 1", "Video 1", "Video 2")

	// As a picture of one frame.
	must(t, c.act("/sources/"+ids[0]+"/use", url.Values{"use": {"picture"}, "on": {"1"}}), 204)
	must(t, c.get("/"+q+"&source="+ids[0]), 200, "&lt;Video 1&gt;", "&lt;Picture 2&gt;", "Frame 44 of 49 of a video")
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"x"}, "seconds": {"2"}}), 400, "still reading the frame")
	id, _ := strconv.ParseInt(ids[0], 10, 64)
	if _, err := st.SetFrame(p.Part, id, 10, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	gen("<Picture 1> looks at <Video 1>.")
	if r = fake.films[len(fake.films)-1]; len(r.RefVideos) != 1 || len(r.Refs) != 2 {
		t.Errorf("%d videos, %d pictures", len(r.RefVideos), len(r.Refs))
	}

	// Following a whole video is not going on from it.
	must(t, c.act("/sources/"+itoa(pic.ID)+"/use", url.Values{"use": {"picture"}, "on": {"0"}}), 204)
	must(t, c.act("/sources/"+ids[0]+"/use", url.Values{"use": {"picture"}, "on": {"0"}}), 204)
	gen("<Video 1> again.")
	imgs, _ = st.Images(p.ID)
	if made = imgs[0]; itoa(made.SourceID.Int64) != ids[1] || made.Lineage.Origin == nil || made.Lineage.Origin.As != store.MediaVideo || cutFrom(made) != nil {
		t.Errorf("%+v %+v", made.SourceID, made.Lineage.Origin)
	}

	// Only the sound of one: with a number of its own, and not alone.
	must(t, c.act("/sources/"+ids[0]+"/use", url.Values{"use": {"sound"}, "on": {"1"}}), 204)
	must(t, c.act("/sources/"+ids[0]+"/use", url.Values{"use": {"smell"}, "on": {"1"}}), 400)
	must(t, c.get("/"+q+"&source="+ids[0]), 200, "&lt;Audio 1&gt;", "&lt;Video 1&gt;", "The sound of a video")
	gen("<Video 1> with the noise of <Audio 1>.")
	if r = fake.films[len(fake.films)-1]; len(r.RefVideos) != 1 || len(r.RefAudios) != 1 || len(r.Refs) != 0 {
		t.Errorf("%d videos, %d sounds, %d pictures", len(r.RefVideos), len(r.RefAudios), len(r.Refs))
	}
	imgs, _ = st.Images(p.ID)
	if made = imgs[0]; !strings.Contains(string(made.Request), `"ref_audios":[{"source_id":`+ids[0]+`}]`) || made.Lineage.With[0].As != store.MediaAudio {
		t.Errorf("%s %+v", made.Request, made.Lineage)
	}
	must(t, c.get("/dlg/image/"+itoa(made.ID)+"/info"), 200, "Video 1", "Audio 1")
	must(t, c.act("/sources/"+ids[1]+"/use", url.Values{"use": {"video"}, "on": {"0"}}), 204)
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"x"}, "seconds": {"2"}}), 400, "only from pictures and videos")
	must(t, c.act("/sources/"+ids[1]+"/use", url.Values{"use": {"video"}, "on": {"1"}}), 204)

	// A job that waits for a video or a sound goes with it.
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"x"}, "seconds": {"2"}}), 200)
	id, _ = strconv.ParseInt(ids[1], 10, 64)
	d, err := st.DeleteSource(id)
	if err != nil || len(d.Waiting) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	must(t, c.get("/dlg/image/"+itoa(made.ID)+"/info"), 200, "Video 1", "deleted")
	if err := st.UndoSource(d); err != nil {
		t.Fatal(err)
	}
}
