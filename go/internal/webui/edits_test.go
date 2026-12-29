package webui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

func (c *client) sendFile(path, name string, data []byte) *httptest.ResponseRecorder {
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	w, _ := m.CreateFormFile("file", name)
	w.Write(data)
	m.Close()
	req := httptest.NewRequest("POST", path, &b)
	req.Header.Set("Content-Type", m.FormDataContentType())
	return c.upload(req)
}

func sized(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func onlyEdit(t *testing.T, st *store.Store, folder int64) store.PromptSummary {
	t.Helper()
	ps, err := st.Prompts(folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.Edits() {
			return p
		}
	}
	t.Fatal("no edit prompt")
	return store.PromptSummary{}
}

func TestEditAnImage(t *testing.T) {
	s, st, c, fake := aiServer(t)
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen", LoRAs: []config.LoRA{{Path: "/l/a.safetensors", Scale: 0.8}}}}
	f, _ := st.CreateFolder(0, "f")
	fid := itoa(f.ID)
	p, _ := st.CreateEmptyPrompt(f.ID)
	pid := itoa(p.ID)
	q := "?folder=" + fid + "&prompt=" + pid
	body := must(t, c.get("/"+q), 200, "Prompt:", `data-go="Generate"`, `{"was":"generate"}`, "Add…")
	if strings.Contains(body, "Like the image") || strings.Contains(body, `class="tsrc"`) {
		t.Error("an edit before the image")
	}
	body = must(t, c.get("/parts/"+partOf(pid)+"/sources"), 200, `data-upload="/parts/`+partOf(pid)+`/sources"`, "only with their permission")
	if strings.Contains(body, "Last viewed") {
		t.Error("images that are not there")
	}
	must(t, c.act("/parts/"+partOf(pid)+"/sources", url.Values{}), 400, "Choose an image")
	must(t, c.sendFile("/parts/"+partOf(pid)+"/sources", "x.txt", []byte("hello")), 400, "not an image")
	rec := c.sendFile("/parts/"+partOf(pid)+"/sources", "my photo.png", sized(t, 4100, 1025))
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("HX-Redirect"), "prompt="+pid) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	all, _ := st.Sources(p.Part)
	start := all[0]
	if start.Size() != "2048x512" || !start.Used() {
		t.Errorf("stored %+v", start)
	}
	body = must(t, c.get("/"+q), 200, "Source image", "my photo.png", `data-go="Request edit"`, "No text yet", "Like the image", `aria-checked="true" title="The next image is made from this one as the text says`, "&lt;Picture 1&gt;</span>", "Edit:", `class="tsrc"><i><img src="/img/`+start.UUID+`.thumb"`, `0 <span class="w">edits</span>`)
	for _, no := range []string{`class="vdel"`, `id="grev"`, "/redraw", "rev0", "describe", "seed 0"} {
		if strings.Contains(body, no) {
			t.Errorf("the page has %q", no)
		}
	}
	must(t, c.get("/sources/"+itoa(start.ID)+"/info"), 200, "my photo.png", "2048x512")
	must(t, c.act("/sources/"+itoa(start.ID)+"/rename", url.Values{"name": {"the hero"}}), 204)
	must(t, c.get("/"+q+"&source="+itoa(start.ID)), 200, `data-info="s`+itoa(start.ID)+`"`, ">the hero</span>", `value="the hero"`, `placeholder="my photo.png"`)
	must(t, c.get("/sources/"+itoa(start.ID)+"/info"), 200, "the hero", "Added as", "my photo.png")

	if tiles := must(t, c.get("/col/prompts"+q), 200, `<div class="noimg">`); strings.Count(tiles, start.UUID) != 1 {
		t.Error("the source is not only little on the tile")
	}

	// Without its mark the text describes an image; what is around the text comes along only when that changed.
	mark := func(on string) {
		must(t, c.act("/sources/"+itoa(start.ID)+"/use", url.Values{"use": {"picture"}, "on": {on}}), 204)
	}
	mark("0")
	rec = c.get("/col/sources" + q + "&was=edit")
	body = must(t, rec, 200, `{"was":"generate"}`, `aria-checked="false"`, `id="genbtn" hx-swap-oob="true" data-go="Generate" data-needtext`, `id="namelabel" hx-swap-oob="true"`, "Prompt:", `id="runcfg"`)
	if strings.Contains(body, "Like the image") || !strings.Contains(rec.Header().Get("HX-Trigger"), "mig:ai") {
		t.Error("still an edit: " + rec.Header().Get("HX-Trigger"))
	}
	if body = must(t, c.get("/col/sources"+q+"&was=generate"), 200); strings.Contains(body, "genbtn") {
		t.Error("nothing changed")
	}
	mark("1")
	must(t, c.get("/col/sources"+q+"&was=generate"), 200, `data-go="Request edit" hx-post`, "Like the image", `id="helpbtn" hx-swap-oob="true" hidden`, "Edit:")

	// An edit: exactly what is sent.
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {" "}}), 400, "Write first what to change")
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"Remove the hand."}, "seeds": {"7"}, "asap": {"1"}}), 200, "rev1 saved")
	must(t, c.get("/?queue"), 200, "edit with default 2048x512 seed 7")
	drain(s)
	if len(fake.reqs) != 1 {
		t.Fatalf("%d requests", len(fake.reqs))
	}
	file, _ := os.ReadFile(filepath.Join(st.Dir, filepath.FromSlash(start.File)))
	r := fake.reqs[0]
	if r.Mode != "edit" || r.Prompt != "Remove the hand." || r.Seed != 7 || r.Size != "2048x512" || r.Model != "qwen" || r.Strength != nil ||
		len(r.LoRAPaths) != 1 || r.Image != base64.StdEncoding.EncodeToString(file) {
		t.Errorf("request: %.300v", r)
	}
	ims, _ := st.Images(p.ID)
	res := ims[0]
	if res.Origin != "edit" || res.SourceID.Int64 != start.ID || !strings.Contains(string(res.Request), `"image":{"source_id":`+itoa(start.ID)+`}`) || !strings.Contains(string(res.Request), `"mode":"edit"`) {
		t.Errorf("%+v %s", res, res.Request)
	}
	body = must(t, c.get("/"+q), 200, "Edit this one next", "Edit this image in a new prompt", `class="del"`)
	if strings.Contains(body, "/redraw\"") || strings.Contains(body, "pick=model") || !strings.Contains(body, "/redraw?pick=again") {
		t.Error("an edit can be redrawn, or not made again")
	}
	must(t, c.get("/dlg/image/"+itoa(res.ID)+"/info"), 200, "Edited from", "Remove the hand.")
	dlg := must(t, c.get("/dlg/image/"+itoa(res.ID)+"/redraw?pick=again"), 200, "Make this edit again", `name="how" value="regenerate"`, "Remove the hand.")
	if strings.Contains(dlg, "Redraw this picture") || strings.Contains(dlg, `name="preset"`) {
		t.Error("an edit can be redrawn in the panel")
	}
	must(t, c.act("/images/"+itoa(res.ID)+"/again", url.Values{"preset": {""}}), 400, "cannot be redrawn")

	// The slot machine icon: the same change of the same image, new seeds, under rev1.
	fake.reqs = nil
	must(t, c.act("/images/"+itoa(res.ID)+"/again", url.Values{"how": {"regenerate"}, "rcount": {"2"}, "asap": {"1"}}), 204)
	drain(s)
	if len(fake.reqs) != 2 {
		t.Fatalf("%d requests", len(fake.reqs))
	}
	for _, r := range fake.reqs {
		if r.Mode != "edit" || r.Prompt != "Remove the hand." || r.Seed == 7 || r.Image != base64.StdEncoding.EncodeToString(file) {
			t.Errorf("again: %.200v", r)
		}
	}
	ims, _ = st.Images(p.ID)
	if len(ims) != 3 || ims[0].Origin != "edit" || ims[0].SourceID.Int64 != start.ID || ims[0].RevisionID != res.RevisionID {
		t.Errorf("again: %+v", ims[0])
	}

	// The next one from the result, in a size of its own.
	must(t, c.act("/images/"+itoa(res.ID)+"/base"+q+"&image="+itoa(res.ID), nil), 200, "Edited next")
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"Add a hat."}, "size": {"512x512"}}), 200, "rev2 saved")
	drain(s)
	if ims, _ = st.Images(p.ID); ims[0].Lineage.Origin.From.Drip != res.ID || ims[0].Size != "512x512" {
		t.Errorf("%+v", ims[0])
	}
	// It has a copy of the result, which stays when that is deleted, and makes the edit again.
	last := ims[0]
	if _, err := st.DeleteImage(res.ID); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/images/"+itoa(last.ID)+"/again", url.Values{"how": {"regenerate"}, "rcount": {"1"}, "asap": {"1"}}), 204)
	// Without the source it cannot be made again.
	must(t, c.act("/sources/"+itoa(last.SourceID.Int64)+"/delete"+q, nil), 200, "Source deleted.")
	must(t, c.act("/images/"+itoa(last.ID)+"/again", url.Values{"how": {"regenerate"}, "rcount": {"1"}}), 400, "is deleted")
	must(t, c.act("/sources/"+itoa(start.ID)+"/use", url.Values{"use": {"picture"}, "on": {"1"}}), 204)
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"Add a hat."}}), 200)
}

// An edit from several images: their numbers, what is sent and recorded, and made again.
func TestEditFromSeveral(t *testing.T) {
	s, st, c, fake := aiServer(t)
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "Qwen-Image"}, "flux": {Model: "x/FLUX.2-klein"}}
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEmptyPrompt(f.ID)
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	for i := range 5 {
		must(t, c.sendFile("/parts/"+partOf(pid)+"/sources", "p.png", sized(t, 64+32*i, 64)), 204)
	}
	all, _ := st.Sources(p.Part)
	if len(all.Pictures()) != 5 {
		t.Fatalf("%+v", all)
	}
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"x"}, "preset": {"flux"}}), 400, "4 images at most")
	use := func(i int, on string) {
		must(t, c.act("/sources/"+itoa(all[i].ID)+"/use", url.Values{"use": {"picture"}, "on": {on}}), 204)
	}
	use(0, "0")
	use(2, "0")
	must(t, c.act("/sources/"+itoa(all[4].ID)+"/move", url.Values{"index": {"0"}}), 204) // now 4, 1, 3
	body := must(t, c.get("/"+q), 200, "&lt;Picture 1&gt;</span>", "&lt;Picture 3&gt;</span>", "put the green hat from <Picture 2>")
	if strings.Contains(body, "&lt;Picture 4&gt;</span>") {
		t.Error("a number for one that is not used")
	}
	data := func(i int) string {
		b, _ := os.ReadFile(filepath.Join(st.Dir, filepath.FromSlash(all[i].File)))
		return base64.StdEncoding.EncodeToString(b)
	}
	sent := func(size string) {
		t.Helper()
		drain(s)
		if len(fake.reqs) != 1 {
			t.Fatalf("%d requests", len(fake.reqs))
		}
		r := fake.reqs[0]
		if r.Mode != "edit" || r.Size != size || r.Image != data(4) || len(r.Refs) != 2 || r.Refs[0] != data(1) || r.Refs[1] != data(3) {
			t.Errorf("sent %.200v", r)
		}
		fake.reqs = nil
	}
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"The hat from <Picture 2>."}, "preset": {"default"}}), 200)
	sent("192x64")
	ims, _ := st.Images(p.ID)
	res := ims[0]
	if l := res.Lineage; l.Origin == nil || l.Origin.Drip != all[4].ID || len(l.With) != 2 || l.With[1].Drip != all[3].ID {
		t.Errorf("lineage %+v", l)
	}
	must(t, c.get("/dlg/image/"+itoa(res.ID)+"/info"), 200, "Made from &lt;Picture 1&gt;", "&lt;Picture 3&gt;")
	again := url.Values{"how": {"regenerate"}, "rcount": {"1"}, "asap": {"1"}}
	must(t, c.act("/images/"+itoa(res.ID)+"/again", again), 204)
	sent("192x64")

	// A copy of the result knows them all.
	if x, err := st.EditNext(p.Part, res.ID); err != nil || len(x.Lineage.Origin.With) != 2 {
		t.Errorf("%+v %v", x, err)
	} else {
		must(t, c.get("/sources/"+itoa(x.ID)+"/info"), 200, "Copy of", "Edited from", "and from")
		must(t, c.get("/"+q+"&image="+itoa(res.ID)), 200, "Edited next")
		_, _ = st.DeleteSource(x.ID)
	}
	for _, i := range []int{1, 3, 4} {
		use(i, "1")
	}

	// Ask AI sees them with their names, or is told of them.
	fake.answer = "Put the hat from <Picture 2> on the possum in <Picture 1>."
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {""}, "request": {"hat on"}}), 200)
	drain(s)
	parts, ok := fake.chats[0].Messages[1].Content.([]mlx.ContentPart)
	if !ok || len(parts) != 7 || parts[2].Text != "<Picture 2>:" || parts[3].ImageURL == nil || !strings.HasPrefix(parts[6].Text, "There are 3 pictures, <Picture 1> to <Picture 3>.") {
		t.Errorf("%+v", fake.chats[0].Messages[1])
	}

	// Without one of them it cannot be made again, and what waits for it goes.
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"Once more."}, "asap": {"0"}}), 200)
	must(t, c.act("/sources/"+itoa(all[3].ID)+"/delete"+q, nil), 200)
	if js, _ := st.QueuedJobs(); len(js) != 0 {
		t.Errorf("%d jobs wait for it", len(js))
	}
	must(t, c.act("/images/"+itoa(res.ID)+"/again", again), 400, "is deleted")
	must(t, c.get("/dlg/image/"+itoa(res.ID)+"/info"), 200, "&lt;Picture 3&gt;")
}

func TestEditInNewPrompt(t *testing.T) {
	s, st, c, _ := aiServer(t)
	s.cfg().Presets["fast"] = config.Preset{Model: "fast"}
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "A cook.")
	newPrompt(st, f.ID, "other")
	st.SetPromptPreset(p.ID, "fast")
	img := store.Image{PromptID: p.ID, RevisionID: v.ID, Origin: "generate", Size: "16x16", Request: []byte("{}")}
	if err := st.AddImage(&img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.get("/"+q), 200, "/images/"+itoa(img.ID)+"/edit")
	must(t, c.get("/images/"+itoa(img.ID)+"/edit"), 200, "In which folder?", `value="`+itoa(f.ID)+`"><span>f`, img.UUID)
	must(t, c.act("/images/"+itoa(img.ID)+"/edit", nil), 404)
	must(t, c.act("/images/"+itoa(img.ID)+"/edit", url.Values{"folder": {itoa(f.ID)}}), 204)
	e := onlyEdit(t, st, f.ID)
	if e.Position != 2 || e.PresetName.String != "fast" || e.Images != 0 || e.Thumb == "" {
		t.Errorf("%+v", e)
	}
	// "Add…" offers what was looked at; the copies are not listed.
	n, _ := st.CreateEmptyPrompt(f.ID)
	body := must(t, c.get("/parts/"+partOf(itoa(n.ID))+"/sources"), 200, "Last viewed", `{"image":"`+itoa(img.ID)+`"}`)
	if strings.Count(body, "Take a copy of ") != 1 {
		t.Error("more than the one image")
	}
	must(t, c.act("/parts/"+partOf(itoa(n.ID))+"/sources", url.Values{"image": {itoa(img.ID)}}), 204)
	if ps, _ := st.Prompts(f.ID); ps[len(ps)-1].Thumb == "" {
		t.Error("no start image")
	}
	must(t, c.act("/prompts/"+itoa(n.ID)+"/copy", nil), 204)

	// Deleting an edit goes back to the image it was made from, while there is one.
	deleted := func(id int64, want sel) {
		t.Helper()
		rec := c.act("/prompts/"+itoa(id)+"/delete", nil)
		must(t, rec, 204)
		if got := rec.Header().Get("HX-Redirect"); got != want.URL() {
			t.Errorf("went to %s, not %s", got, want.URL())
		}
	}
	deleted(e.ID, sel{Folder: f.ID, Prompt: p.ID, Image: img.ID})
	if _, err := st.DeleteImage(img.ID); err != nil {
		t.Fatal(err)
	}
	deleted(n.ID, sel{Folder: f.ID})
}

func TestAIForEdits(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEmptyPrompt(f.ID)
	if _, err := st.AddSource(p.Part, pngBytes(t), "a.png", 0, store.Lineage{}); err != nil {
		t.Fatal(err)
	}
	pid := itoa(p.ID)
	q := "?prompt=" + pid
	// Before the first instruction, Request edit may ask instead (editor.js).
	must(t, c.get("/col/aibar"+q), 200, `class="aiask" data-first`)
	fake.answer = "Remove the extra hand. Keep everything else exactly the same."
	ask := func(text, req string) []mlx.ChatRequest {
		t.Helper()
		fake.chats = nil
		must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {text}, "request": {req}}), 200)
		drain(s)
		return fake.chats
	}
	got := ask("", "one hand less")
	if len(got) != 1 || !strings.Contains(got[0].Messages[0].Content.(string), "image editing model") {
		t.Fatalf("%+v", got)
	}
	parts, ok := got[0].Messages[1].Content.([]mlx.ContentPart)
	if !ok || len(parts) != 2 || !strings.HasPrefix(parts[0].ImageURL.URL, "data:image/jpeg") || !strings.Contains(parts[1].Text, "one hand less") {
		t.Fatalf("%+v", got[0].Messages[1])
	}
	must(t, c.get("/col/aibar"+q), 200, "Remove the extra hand.", "Accept")
	// Retry is the same question, still about an edit.
	fake.chats = nil
	must(t, c.act("/parts/"+partOf(pid)+"/ai/retry"+q, nil), 200)
	drain(s)
	if len(fake.chats) != 1 || !strings.Contains(fake.chats[0].Messages[0].Content.(string), "image editing model") {
		t.Fatalf("%+v", fake.chats)
	}
	must(t, c.act("/parts/"+partOf(pid)+"/ai/accept"+q, url.Values{"text": {""}}), 200, "rev1 saved")
	if body := c.get("/col/aibar" + q).Body.String(); strings.Contains(body, "data-first") {
		t.Error("the shortcut after the first instruction")
	}
	// A model that cannot see answers without the image.
	fake.blind = true
	if got = ask("Remove the hand.", "both hands"); len(got) != 2 {
		t.Fatalf("%d questions", len(got))
	}
	if text, ok := got[1].Messages[1].Content.(string); !ok || !strings.Contains(text, "Remove the hand.") || !strings.Contains(text, "both hands") {
		t.Errorf("%+v", got[1].Messages[1])
	}
	must(t, c.act("/parts/"+partOf(pid)+"/ai/describe"+q, nil), 400, "describe the image in another one")
}

func TestModelThatCannotEdit(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEmptyPrompt(f.ID)
	st.AddSource(p.Part, pngBytes(t), "", 0, store.Lineage{})
	fake.fail = mlx.ErrNoEdit
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate?prompt="+itoa(p.ID), url.Values{"text": {"x"}}), 200)
	drain(s)
	must(t, c.get("/?queue"), 200, "cannot edit images. Qwen-Image 2.1 and FLUX.2 klein can")
}

func TestSizes(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}, "other": {Model: "other"}}
	if _, err := s.cfg().Update(func(n *config.Config) error { n.Presets = s.cfg().Presets; return nil }); err != nil {
		t.Fatal(err)
	}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	must(t, c.get("/?settings=general"), 200, "Image and video sizes", "512x512\n640x640")
	must(t, c.act("/settings/sizes", url.Values{"text": {"640x480\nhuge"}}), 200, "Line 2: &#34;huge&#34; is not a size", "640x480\nhuge</textarea>", "changed")
	must(t, c.act("/settings/sizes", url.Values{"text": {"640x480\r\n 512 X 768 \r\n"}}), 200, "Saved.", "640x480\n512x768\n</textarea>")
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEmptyPrompt(f.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	generate := func(size, custom string) {
		t.Helper()
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"text": {"a fox"}, "size": {size}, "custom": {custom}}), 200)
		drain(s)
	}
	selected := func(size string) {
		t.Helper()
		must(t, c.get("/"+q), 200, `<option value="`+size+`" selected>`)
	}
	selected("640x480") // the first one
	generate("512x768", "")
	selected("512x768")
	// Another model leaves the size as it is chosen on the page.
	must(t, c.act("/prompts/"+itoa(p.ID)+"/preset"+q, url.Values{"preset": {"other"}, "size": {"640x480"}}), 200, `<option value="640x480" selected>`)
	must(t, c.act("/prompts/"+itoa(p.ID)+"/preset"+q, url.Values{"preset": {""}, "size": {"custom"}, "custom": {"96x"}}), 200, `<option value="custom" selected>`, `value="96x"`)
	generate("custom", "96x64")
	must(t, c.get("/"+q), 200, `<option value="custom" selected>`, `value="96x64"`)
	if r := fake.reqs[1]; r.Size != "96x64" {
		t.Errorf("sent %s", r.Size)
	}
	// A redraw is not what the prompt is drawn at.
	ims, _ := st.Images(p.ID)
	must(t, c.act("/images/"+itoa(ims[0].ID)+"/again", url.Values{"size": {"640x480"}, "preset": {""}}), 204)
	drain(s)
	must(t, c.get("/"+q), 200, `value="96x64"`)
	if size, err := st.LastSize(p.ID); err != nil || size != "96x64" {
		t.Error(size, err)
	}
	// None asked for: the first one.
	generate("", "")
	if r := fake.reqs[len(fake.reqs)-1]; r.Size != "640x480" {
		t.Errorf("sent %q", r.Size)
	}
	must(t, c.act("/settings/sizes", url.Values{"text": {""}}), 200, "512x512\n640x640")
}

func TestAwaitedImage(t *testing.T) {
	s, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEmptyPrompt(f.ID)
	if _, err := st.AddSource(p.Part, pngBytes(t), "a.png", 0, store.Lineage{}); err != nil {
		t.Fatal(err)
	}
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	// A page waits for its result only while there is no other image in the queue.
	gen := func(v url.Values) string {
		t.Helper()
		v.Set("text", "Remove the hand.")
		rec := c.act("/parts/"+partOf(pid)+"/generate"+q, v)
		must(t, rec, 200)
		return rec.Header().Get("HX-Trigger")
	}
	if h := gen(url.Values{"count": {"2"}}); strings.Contains(h, "mig:await") {
		t.Error("two images: " + h)
	}
	if h := gen(url.Values{}); strings.Contains(h, "mig:await") {
		t.Error("behind others: " + h)
	}
	drain(s)
	h := gen(url.Values{"asap": {"1"}})
	js, _ := st.QueuedJobs()
	job := "/jobs/" + itoa(js[0].ID) + "/result"
	if !strings.Contains(h, `"mig:await":{"job":`+itoa(js[0].ID)+`}`) || !strings.Contains(h, "mig:toast") {
		t.Error(h)
	}
	must(t, c.get(job), 202)
	drain(s)
	ims, _ := st.Images(p.ID)
	if body := must(t, c.get(job), 200); body != itoa(ims[0].ID) {
		t.Errorf("result %q, image %d", body, ims[0].ID)
	}
	gen(url.Values{})
	must(t, c.get(job), 204) // more work came
	drain(s)
	must(t, c.get("/jobs/999999/result"), 204)

	// The same for Generate.
	g, _, _ := newPrompt(st, f.ID, "A cat.")
	rec := c.act("/parts/"+partOf(itoa(g.ID))+"/generate?folder="+itoa(f.ID)+"&prompt="+itoa(g.ID), url.Values{"text": {"A cat."}})
	if must(t, rec, 200); !strings.Contains(rec.Header().Get("HX-Trigger"), "mig:await") {
		t.Error("Generate: " + rec.Header().Get("HX-Trigger"))
	}
	drain(s)
}

func TestReplaceSource(t *testing.T) {
	_, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEmptyPrompt(f.ID)
	pid := itoa(p.ID)
	c.sendFile("/parts/"+partOf(pid)+"/sources", "a.png", sized(t, 64, 64))
	all, _ := st.Sources(p.Part)
	old := itoa(all[0].ID)
	rec := c.sendFile("/sources/"+old+"/replace?folder="+itoa(f.ID)+"&prompt="+pid+"&source="+old, "b.png", sized(t, 64, 64))
	all, _ = st.Sources(p.Part)
	if rec.Code != 200 || len(all) != 1 || all[0].Name != "b.png" || !strings.Contains(rec.Body.String(), "Source replaced.") ||
		!strings.Contains(rec.Header().Get("HX-Replace-Url"), "source="+itoa(all[0].ID)) {
		t.Fatalf("%d %s %v %+v", rec.Code, rec.Body, rec.Header(), all)
	}
	undo := regexp.MustCompile(`/sources-undo/[^"/]+`).FindString(rec.Body.String())
	must(t, c.act(undo, url.Values{}), 200)
	if all, _ = st.Sources(p.Part); len(all) != 1 || itoa(all[0].ID) != old {
		t.Errorf("%+v", all)
	}
	must(t, c.act("/sources/"+old+"/replace", url.Values{}), 400, "Choose an image")
}
