package webui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// fakeMLX records requests and answers with a PNG after one progress step
// with a preview; during that step it runs during(), so a test can look at
// the running job.
type fakeMLX struct {
	t      *testing.T
	png    []byte
	reqs   []mlx.ImageRequest
	films  []mlx.VideoRequest
	sounds []mlx.SoundRequest
	speech int // seconds of the next recordings
	fail   error
	during func()
	late   bool // finish even when cancelled (the stop came too late)
	// chat
	chats  []mlx.ChatRequest
	answer string
	blind  bool // refuses images
}

func (f *fakeMLX) Chat(ctx context.Context, req mlx.ChatRequest, on func(string)) (string, error) {
	f.chats = append(f.chats, req)
	if _, parts := req.Messages[len(req.Messages)-1].Content.([]mlx.ContentPart); parts && f.blind {
		return "", mlx.ErrBlind
	}
	if f.fail != nil {
		return "", f.fail
	}
	if on != nil {
		on(f.answer[:len(f.answer)/2])
	}
	if f.during != nil {
		f.during()
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return f.answer, nil
}

func (f *fakeMLX) GenerateImage(ctx context.Context, req mlx.ImageRequest, on func(mlx.Progress)) ([]byte, error) {
	f.reqs = append(f.reqs, req)
	if f.fail != nil {
		return nil, f.fail
	}
	on(mlx.Progress{Stage: "Generating", Step: 1, Total: 8, Preview: base64.StdEncoding.EncodeToString([]byte("JPEGDATA")), Mime: "image/jpeg"})
	if f.during != nil {
		f.during()
	}
	if ctx.Err() != nil && !f.late {
		return nil, ctx.Err()
	}
	return f.png, nil
}

// drain runs queued jobs until none is left.
func drain(s *Server) int {
	n := 0
	for {
		r := s.chatRunner
		j, ok := r.next()
		if !ok {
			r = s.runner
			if j, ok = r.next(); !ok {
				return n
			}
		}
		r.runJob(context.Background(), j)
		n++
	}
}

func TestGenerateQueue(t *testing.T) {
	s, st := newTestServer(t)
	g := 2.5
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{
		"default": {Model: "qwen"},
		"guided":  {Model: "qwen-g", GuidanceScale: &g, NegativePrompt: "blurry"},
	}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	c := newClient(t, s.Handler())
	c.login(t)

	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	body := must(t, c.get("/"+q), 200, `<option value="512x512" selected>`, `id="genbtn"`, `<span class="lbl">Queue</span></a>`)
	_ = body

	// Empty text is refused; typed seeds win over the count.
	if rec := c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"asap": {"1"}, "text": {"  "}}); rec.Code != 400 {
		t.Errorf("empty: %d", rec.Code)
	}
	rec := c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"asap": {"1"}, "text": {"a fox"}, "size": {"512x512"}, "count": {"8"}, "seeds": {"7, 8"}})
	must(t, rec, 200, "rev1 saved")
	if !strings.Contains(rec.Header().Get("HX-Trigger"), "Queued 2 images.") {
		t.Errorf("toast: %v", rec.Header())
	}
	// The status shows the queue; the strip shows the prompt's waiting jobs.
	must(t, c.get("/col/status"), 200, "2 waiting")
	must(t, c.get("/col/pjobs"+q), 200, "Cancel all 2 waiting")
	must(t, c.get("/col/strip"+q), 200, "default 512x512 seed 7", "default 512x512 seed 8", `class="waitshot"`)

	// Run one; look at it while it runs.
	var during, preview string
	fake.during = func() {
		during = c.get("/col/status").Body.String() + c.get("/col/pjobs"+q).Body.String()
		jobs, _ := st.RunningJobs()
		preview = c.get("/jobs/" + itoa(jobs[0].ID) + "/preview").Body.String()
	}
	if n := drain(s); n != 2 {
		t.Fatalf("ran %d", n)
	}
	fake.during = nil
	if !strings.Contains(during, "Sloppifying 1/8") || !strings.Contains(during, "/preview?n=1") || !strings.Contains(during, `class="pjob run"`) {
		t.Errorf("status while running: %s", during)
	}
	if preview != "JPEGDATA" {
		t.Errorf("preview %q", preview)
	}
	r0 := fake.reqs[0]
	if r0.Model != "qwen" || r0.Size != "512x512" || r0.Seed != 7 || r0.Prompt != "a fox" || !r0.Preview || r0.PreviewMaxSide != 256 {
		t.Errorf("request %+v", r0)
	}
	imgs, _ := st.Images(p.ID)
	if len(imgs) != 2 || !imgs[0].JobID.Valid || imgs[1].Seed != 7 || strings.Contains(string(imgs[0].Request), "preview") {
		t.Fatalf("images %+v", imgs)
	}

	// Generate with changed text makes v2 first; a prompt preset wins.
	st.SetPromptPreset(p.ID, "guided")
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"a red fox"}, "count": {"1"}}), 200, "rev2 saved")
	drain(s)
	last := fake.reqs[len(fake.reqs)-1]
	if last.Model != "qwen-g" || last.NegativePrompt != "blurry" || last.Size != "512x512" || last.Prompt != "a red fox" {
		t.Errorf("guided request %+v", last)
	}

	must(t, c.get("/"+q), 200, `title="guided: qwen-g, `)

	// Generate image: the stored request, no matter today's preset, with a new seed.
	src := imgs[1] // seed 7, v1, default
	again := func(img store.Image) url.Values {
		return url.Values{"how": {"regenerate"}, "rcount": {"1"}, "asap": {"1"}, "steps": {strings.TrimPrefix(itoa(int64(img.Steps)), "0")}, "guidance": {numPtr(img.GuidanceScale)}, "negative": {img.NegativePrompt}}
	}
	must(t, c.act("/images/"+itoa(src.ID)+"/again", again(src)), 204)
	drain(s)
	rp := fake.reqs[len(fake.reqs)-1]
	if rp.Model != "qwen" || rp.Seed == 7 || rp.Prompt != "a fox" || rp.Size != "512x512" {
		t.Errorf("regenerated %+v", rp)
	}

	// Redraw: image-to-image from the PNG, bigger size, strength 0.5, the
	// stored request referencing the source.
	body = must(t, c.get("/"+q+"&image="+itoa(src.ID)), 200, `data-seed="7"`, "/dlg/image/"+itoa(src.ID)+"/redraw", "&amp;view=read\"", ">rev1</button>", `src="/img/`+src.UUID+`"`)
	if strings.Contains(strings.ReplaceAll(body, "nodownload", ""), "download") {
		t.Error("a download button is back")
	}
	must(t, c.get("/col/diff"+q+"&view=read&diff="+itoa(src.RevisionID)), 200, "<h2>rev1", `data-view="read"`, "a fox")
	must(t, c.get("/dlg/image/"+itoa(src.ID)+"/redraw"), 200, `<option value="512x512">512x512 (same)`, `<option value="1024x1024">1024x1024</option>`, `<option value="1600x896">1600x896 (crops the edges)</option>`, "default (same)", `name="preset" value="guided"`, `aria-label="Prompt">a fox</div>`)
	if rec := c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {"bad"}}); rec.Code != 400 {
		t.Errorf("bad redraw size: %d", rec.Code)
	}
	must(t, c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {"1024x1024"}, "preset": {""}}), 204)
	drain(s)
	up := fake.reqs[len(fake.reqs)-1]
	if up.Image != base64.StdEncoding.EncodeToString(pngBytes(t)) || up.Strength == nil || *up.Strength != 0.5 || up.Size != "1024x1024" || up.Seed != 7 {
		t.Errorf("redraw %+v", up.Size)
	}
	imgs, _ = st.Images(p.ID)
	if imgs[0].Origin != "redraw" || imgs[0].SourceImageID.Int64 != src.ID || !strings.Contains(string(imgs[0].Request), `"image":{"drip_id":`+itoa(src.ID)+`}`) {
		t.Errorf("redrawn image %+v %s", imgs[0].Origin, imgs[0].Request)
	}
	// With another model: its settings, the same revision and start image.
	if rec := c.act("/images/"+itoa(src.ID)+"/again", url.Values{"preset": {"nope"}}); rec.Code != 400 {
		t.Errorf("unknown preset: %d", rec.Code)
	}
	must(t, c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {src.Size}, "preset": {"guided"}}), 204)
	must(t, c.get("/col/strip"+q), 200, "redraw #"+itoa(src.ID)+" at 512x512 with guided", `class="waitshot"`)
	drain(s)
	up = fake.reqs[len(fake.reqs)-1]
	if up.Model != "qwen-g" || up.GuidanceScale == nil || up.NegativePrompt != "blurry" || up.Image == "" || up.Size != "512x512" || up.Seed != 7 {
		t.Errorf("redraw with another model: %s %s", up.Model, up.Size)
	}
	if im, _ := st.Images(p.ID); im[0].PresetName != "guided" || im[0].Model != "qwen-g" || im[0].RevisionID != src.RevisionID || im[0].SourceImageID.Int64 != src.ID {
		t.Errorf("redrawn image %+v", im[0])
	}
	// Pixel variations: the same seed and start image in growing sizes.
	must(t, c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {src.Size}, "preset": {""}, "vary": {"size"}, "vcount": {"5"}, "vstep": {"32"}}), 204)
	if rec := c.act("/images/"+itoa(src.ID)+"/again", url.Values{"preset": {""}, "vary": {"size"}, "vcount": {"5"}, "vstep": {"7"}}); rec.Code != 400 {
		t.Errorf("odd step: %d", rec.Code)
	}
	first := len(fake.reqs)
	if n := drain(s); n != 5 {
		t.Fatalf("%d variations", n)
	}
	got := map[string]bool{}
	for _, rq := range fake.reqs[first:] {
		got[rq.Size] = true
		if rq.Seed != 7 || rq.Image == "" {
			t.Errorf("variation %s: seed %d", rq.Size, rq.Seed)
		}
	}
	if len(got) != 5 || !got["512x512"] || !got["544x544"] || !got["640x640"] {
		t.Errorf("variation sizes %v", got)
	}
	// A custom size comes as two fields; ASAP unticked queues in the background.
	rec = c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {"custom"}, "cw": {"640"}, "ch": {"704"}, "preset": {""}})
	if must(t, rec, 204); !strings.Contains(rec.Header().Get("HX-Trigger"), "Queued 1 image in the background.") {
		t.Errorf("toast: %v", rec.Header())
	}
	drain(s)
	if rq := fake.reqs[len(fake.reqs)-1]; rq.Size != "640x704" {
		t.Errorf("custom size %s", rq.Size)
	}
	if rec := c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {"custom"}, "cw": {""}, "ch": {"704"}, "preset": {""}}); rec.Code != 400 {
		t.Errorf("half a custom size: %d", rec.Code)
	}
	// Random seeds: the same size and start image, the same seeds per model.
	must(t, c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {src.Size}, "preset": {"", "guided"}, "vary": {"seed"}, "vcount": {"3"}}), 204)
	first = len(fake.reqs)
	if n := drain(s); n != 6 {
		t.Fatalf("%d seed variations", n)
	}
	seeds := map[int64]int{}
	for _, rq := range fake.reqs[first:] {
		seeds[rq.Seed]++
		if rq.Size != src.Size || rq.Image == "" || rq.Seed == 7 {
			t.Errorf("seed variation %s %d", rq.Size, rq.Seed)
		}
	}
	if im, _ := st.Images(p.ID); len(seeds) != 3 || seeds[im[0].Seed] != 2 {
		t.Errorf("seeds %v", seeds)
	}
	// A single ticket: one redraw, at the strength asked for or the usual one.
	for typed, want := range map[string]float64{"": gen.DefaultStrength, "0.3": 0.3, "1": 1} {
		must(t, c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {src.Size}, "preset": {""}, "vary": {""}, "strength": {typed}}), 204)
		first = len(fake.reqs)
		if n := drain(s); n != 1 {
			t.Fatalf("%d images of a single ticket", n)
		}
		if rq := fake.reqs[first]; rq.Size != src.Size || rq.Image == "" || rq.Seed != 7 || rq.Strength == nil || *rq.Strength != want {
			t.Errorf("strength %q: %s %d %v", typed, rq.Size, rq.Seed, rq.Strength)
		}
	}
	must(t, c.get("/dlg/image/"+itoa(src.ID)+"/estimate?preset=&strength=0.3"), 200, `id="est-" hx-swap-oob="true">1 image`)
	for _, bad := range []string{"0", "1.1", "x"} {
		if rec := c.act("/images/"+itoa(src.ID)+"/again", url.Values{"preset": {""}, "strength": {bad}}); rec.Code != 400 {
			t.Errorf("strength %s: %d", bad, rec.Code)
		}
	}
	// Several models: an image each; none is an error.
	if rec := c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {src.Size}}); rec.Code != 400 {
		t.Errorf("no model: %d", rec.Code)
	}
	rec = c.act("/images/"+itoa(src.ID)+"/again", url.Values{"size": {src.Size}, "preset": {"", "guided", "guided"}, "asap": {"1"}})
	if must(t, rec, 204); !strings.Contains(rec.Header().Get("HX-Trigger"), "Queued 2 images.") {
		t.Errorf("toast: %v", rec.Header())
	}
	if n := drain(s); n != 2 {
		t.Errorf("%d jobs for two models", n)
	}
	// Generating the redraw again sends the same source PNG again.
	must(t, c.act("/images/"+itoa(imgs[0].ID)+"/again", again(imgs[0])), 204)
	drain(s)
	if rp := fake.reqs[len(fake.reqs)-1]; rp.Image == "" || rp.Size != "1024x1024" {
		t.Errorf("regenerated redraw %+v", rp.Size)
	}

	// Failures are kept with their error and can be retried.
	fake.fail = errors.New("503 Service Unavailable: Not enough memory to load model")
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"asap": {"1"}, "text": {"a red fox"}, "count": {"1"}}), 200)
	drain(s)
	dlg := must(t, c.get("/?queue"), 200, "Not enough memory", "Retry")
	_ = dlg
	recent, _ := st.RecentJobs(1)
	fake.fail = nil
	must(t, c.act("/jobs/"+itoa(recent[0].ID)+"/retry", nil), 204)
	if n := drain(s); n != 1 {
		t.Errorf("retry ran %d", n)
	}

	// Queue actions: move to priority, cancel, clear.
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"a red fox"}, "count": {"2"}}), 200)
	queued, _ := st.QueuedJobs()
	must(t, c.act("/jobs/"+itoa(queued[1].ID)+"/move", url.Values{"lane": {"priority"}}), 204)
	queued, _ = st.QueuedJobs()
	if queued[0].Lane != store.LanePriority {
		t.Errorf("moved %+v", queued[0])
	}
	must(t, c.get("/?queue"), 200, "Waiting (2)", ">prio<", ">bg<")
	must(t, c.act("/jobs/"+itoa(queued[0].ID)+"/cancel", nil), 200, "Cancelled 1 waiting image.", `"ids":"`+itoa(queued[0].ID)+`"`)
	must(t, c.act("/jobs/"+itoa(queued[0].ID)+"/cancel", nil), 400, "not waiting any more")
	must(t, c.act("/queue/clear", url.Values{"lane": {"background"}}), 204)
	if n := drain(s); n != 0 {
		t.Errorf("ran %d after cancelling", n)
	}
	// The history of finished jobs: offered on the queue page, cleared.
	must(t, c.get("/?queue"), 200, "Clear history", "Recent")
	hr := c.act("/queue/history/clear", nil)
	must(t, hr, 204)
	if h := hr.Header().Get("HX-Trigger"); !strings.Contains(h, "Cleared ") {
		t.Errorf("trigger %s", h)
	}
	if recent, _ := st.RecentJobs(100); len(recent) != 0 {
		t.Errorf("left %d", len(recent))
	}
	if page := must(t, c.get("/?queue"), 200); strings.Contains(page, "Clear history") {
		t.Error("offered with no history")
	}
	// Cancel this prompt's waiting jobs only.
	other, _, _ := newPrompt(st, f.ID, "other")
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"asap": {"1"}, "text": {"a red fox"}, "count": {"3"}}), 200)
	must(t, c.act("/parts/"+partOf(itoa(other.ID))+"/generate?prompt="+itoa(other.ID), url.Values{"asap": {"1"}, "text": {"other"}, "count": {"1"}}), 200)
	before, _ := st.QueuedJobs()
	body = must(t, c.get("/col/pjacts"+q), 200, "Cancel all 3 waiting")
	if strings.Contains(body, "older revs") {
		t.Error("older revs offered with one revision")
	}
	body = must(t, c.act("/prompts/"+pid+"/cancel-queued", nil), 200, "Cancelled 3 waiting images.", "Undo")
	if left, _ := st.QueuedJobs(); len(left) != 1 || left[0].PromptID.Int64 != other.ID {
		t.Errorf("left %+v", left)
	}
	ids := body[strings.Index(body, `"ids":"`)+7:]
	ids = ids[:strings.Index(ids, `"`)]
	must(t, c.act("/jobs/requeue", url.Values{"ids": {ids}}), 200, "3 back in the queue.")
	if after, _ := st.QueuedJobs(); !slices.EqualFunc(before, after, func(a, b store.Job) bool { return a.ID == b.ID && a.Position == b.Position }) {
		t.Errorf("undo: %+v, want %+v", after, before)
	}
	// Only those of older revisions.
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"asap": {"1"}, "text": {"a red fox, new"}, "count": {"2"}}), 200)
	must(t, c.get("/col/pjacts"+q), 200, "Cancel 3 of older revs", "Cancel all 5 waiting")
	must(t, c.act("/prompts/"+pid+"/cancel-queued", url.Values{"older": {"1"}}), 200, "Cancelled 3 waiting images.")
	if n := strings.Count(c.get("/col/strip"+q).Body.String(), `class="waitshot"`); n != 2 {
		t.Errorf("%d tiles, want the 2 of rev3", n)
	}
	st.CancelQueued("")

	// Cancel all waiting, every lane.
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"asap": {"1"}, "text": {"a red fox"}, "count": {"2"}}), 200)
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"a red fox"}, "count": {"3"}}), 200)
	must(t, c.get("/?queue"), 200, "Cancel all waiting")
	must(t, c.get("/col/queuelist"), 200, `id="queuelist"`, "Waiting (") // how the page refreshes itself
	rec = c.act("/queue/clear", nil)
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("HX-Trigger"), "Cancelled 5 waiting jobs.") {
		t.Errorf("clear all: %d %v", rec.Code, rec.Header())
	}
	if n := drain(s); n != 0 {
		t.Errorf("ran %d after cancelling all", n)
	}
	if rec := c.act("/queue/clear", url.Values{"lane": {"nope"}}); rec.Code != 400 {
		t.Errorf("bad lane: %d", rec.Code)
	}
}

func TestManyWaiting(t *testing.T) {
	s, st := newTestServer(t)
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}, "other": {Model: "moss"}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "A")
	p1, v1, _ := newPrompt(st, f.ID, "one")
	p2, v2, _ := newPrompt(st, f.ID, "two")
	enqueue := func(p store.Prompt, v store.Revision, preset string, n int) {
		for range n {
			if _, err := st.Enqueue(store.LaneBackground, []store.NewJob{{PromptID: p.ID, Params: gen.Spec{RevisionID: v.ID, PresetName: preset}}}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Model grouping: after a qwen job, the other qwen job goes next.
	enqueue(p1, v1, "default", 1)
	enqueue(p2, v2, "other", 1)
	enqueue(p1, v1, "default", 1)
	enqueue(p2, v2, "other", 1)
	drain(s)
	models := ""
	for _, r := range fake.reqs {
		models += r.Model + " "
	}
	if models != "qwen qwen moss moss " {
		t.Errorf("order %s", models)
	}
	enqueue(p1, v1, "default", 64)
	// Every waiting image has its tile.
	body := must(t, c.get("/col/strip?prompt="+itoa(p1.ID)), 200, "Cancel all 64 waiting")
	if n := strings.Count(body, `class="waitshot"`); n != 64 {
		t.Errorf("%d tiles", n)
	}
}

func TestGenerateLane(t *testing.T) {
	s, st := newTestServer(t)
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}}
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _, _ := newPrompt(st, f.ID, "x")
	q := "?prompt=" + itoa(p.ID)
	must(t, c.get("/"+q), 200, `name="asap" value="1" checked`)
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"text": {"x"}}), 200)
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"text": {"x"}, "asap": {"1"}}), 200)
	jobs, _ := st.QueuedJobs()
	if len(jobs) != 2 || jobs[0].Lane != store.LanePriority || jobs[1].Lane != store.LaneBackground {
		t.Errorf("lanes %+v", jobs)
	}
}

func TestGenerateOldRevision(t *testing.T) {
	s, st := newTestServer(t)
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}}
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, v1, _ := newPrompt(st, f.ID, "one")
	_, foreign, _ := newPrompt(st, f.ID, "other")
	q := "?prompt=" + itoa(p.ID)
	if strings.Contains(c.get("/"+q).Body.String(), `id="grev"`) {
		t.Error("a choice of one revision")
	}
	st.SaveText(p.Part, "two", "edit", "")
	st.SaveDraft(p.Part, "three")
	must(t, c.get("/col/genrev"+q), 200, `<option value="">latest</option>`, `<option value="`+itoa(v1.ID)+`">rev1</option>`, "rev2")
	gen := func(revision int64) int {
		return c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"text": {"three"}, "revision": {itoa(revision)}}).Code
	}
	if code := gen(v1.ID); code != 200 {
		t.Fatalf("old revision: %d", code)
	}
	if gen(foreign.ID) != 404 || gen(999) != 404 {
		t.Error("a revision of another prompt or none was taken")
	}
	jobs, _ := st.QueuedJobs()
	if len(jobs) != 1 || !strings.Contains(string(jobs[0].Params), `"revision_id":`+itoa(v1.ID)+`,`) {
		t.Errorf("queued %+v", jobs)
	}
	vs, _ := st.Revisions(p.Part)
	if pr, _ := st.Prompt(p.ID); len(vs) != 2 || pr.DraftText.String != "three" {
		t.Errorf("the editor's text was touched: %d revisions, draft %+v", len(vs), pr.DraftText)
	}
}

func TestStopRunningJob(t *testing.T) {
	for _, late := range []bool{false, true} {
		s, st := newTestServer(t)
		s.cfg().Endpoint = "http://mlx"
		s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}}
		fake := &fakeMLX{t: t, png: pngBytes(t), late: late}
		s.SetClient(fake)
		c := newClient(t, s.Handler())
		c.login(t)
		f, _ := st.CreateFolder(0, "F")
		p, _, _ := newPrompt(st, f.ID, "a cat")
		q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"text": {"a cat"}, "size": {"512x512"}, "count": {"1"}, "asap": {"1"}}), 200)
		js, _ := st.QueuedJobs()
		if len(js) != 1 {
			t.Fatalf("queued %d", len(js))
		}
		id := itoa(js[0].ID)
		fake.during = func() {
			must(t, c.get("/col/pjobs"+q), 200, `data-stopjob="`+id+`"`)
			must(t, c.act("/jobs/"+id+"/cancel", nil), 204)
		}
		drain(s)
		j, _ := st.Job(js[0].ID)
		if j.State != store.JobCancelled {
			t.Errorf("late=%v: state %s, want cancelled", late, j.State)
		}
		if imgs, _ := st.Images(p.ID); len(imgs) != 0 {
			t.Errorf("late=%v: %d images saved from a stopped job", late, len(imgs))
		}
		if s.runner.current() != nil {
			t.Errorf("late=%v: runner still busy", late)
		}
		// Nothing runs any more: cancel says so.
		if rec := c.act("/jobs/"+id+"/cancel", nil); rec.Code != 400 {
			t.Errorf("late=%v: cancel a finished job: %d", late, rec.Code)
		}
	}
}

// Deleting what a running job works for stops it; its image goes nowhere, not
// even to the next revision, which gets the deleted one's id.
func TestDeleteWhileRunning(t *testing.T) {
	for _, late := range []bool{false, true} {
		for _, what := range []string{"revisions", "redraw", "prompts", "folders"} {
			s, st := newTestServer(t)
			s.cfg().Endpoint = "http://mlx"
			s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}}
			fake := &fakeMLX{t: t, png: pngBytes(t), late: late}
			s.SetClient(fake)
			c := newClient(t, s.Handler())
			c.login(t)
			f, _ := st.CreateFolder(0, "f")
			p, v, _ := newPrompt(st, f.ID, "a cat")
			job := gen.Spec{RevisionID: v.ID, PresetName: "default", Size: "512x512"}
			url := "/" + what + "/" + itoa(map[string]int64{"revisions": v.ID, "redraw": v.ID, "prompts": p.ID, "folders": f.ID}[what]) + "/delete"
			if what == "redraw" {
				url = "/revisions/" + itoa(v.ID) + "/delete"
				img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "a cat", Request: []byte(`{"model":"qwen","prompt":"a cat","seed":1}`), PresetName: "default", Model: "qwen", Size: "512x512", Seed: 1}
				if err := st.AddImage(img, pngBytes(t)); err != nil {
					t.Fatal(err)
				}
				job = gen.Spec{Origin: gen.Redraw, SourceImageID: img.ID, Size: "1024x1024"}
			}
			if _, err := st.Enqueue(store.LanePriority, []store.NewJob{{PromptID: p.ID, Params: job}}); err != nil {
				t.Fatal(err)
			}
			ran := false
			fake.during = func() {
				ran = true
				if strings.HasPrefix(url, "/revisions/") {
					must(t, c.get("/dlg/revision/"+itoa(v.ID)+"/delete"), 200, "1 job for it")
				}
				must(t, c.act(url, nil), 204)
				s.runner.mu.Lock()
				stopped := s.runner.stopped
				s.runner.mu.Unlock()
				if !stopped {
					t.Errorf("%s late=%v: not stopped", what, late)
				}
				if strings.HasPrefix(url, "/revisions/") {
					if next, _, err := st.SaveText(p.Part, "a dog", "edit", ""); err != nil || next.ID == v.ID {
						t.Errorf("%s: next revision has id %d, that of the deleted %d: %v", what, next.ID, v.ID, err)
					}
				}
			}
			drain(s)
			var images int
			st.DB.QueryRow(`SELECT count(*) FROM drips`).Scan(&images)
			if js, _ := st.RecentJobs(9); !ran || images != 0 || len(js) != 0 || s.runner.current() != nil {
				t.Errorf("%s late=%v: ran %v, %d images, jobs %+v", what, late, ran, images, js)
			}
		}
	}
}

func TestRedrawEstimate(t *testing.T) {
	s, st := newTestServer(t)
	g := 2.5
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen", Steps: 8}, "guided": {Model: "qwen", Steps: 8, GuidanceScale: &g}}
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "one")
	add := func(origin string, secs int) *store.Image {
		img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Model: "qwen", Steps: 8,
			Size: "1024x1024", Origin: origin, Duration: time.Duration(secs) * time.Second}
		if err := st.AddImage(img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		return img
	}
	src := add("generate", 60)
	url := "/dlg/image/" + itoa(src.ID) + "/estimate?size=1024x1024&preset="
	// Only whole images known: a redraw runs half of their steps.
	must(t, c.get(url), 200, ">1 image in about 30 seconds<", ">5 images in about 3 minutes<")
	add("redraw", 40)
	must(t, c.get(url+"&vcount=10"), 200, ">1 image in about 40 seconds<", ">10 images in about 7 minutes<", `id="est-size" hx-swap-oob="true"`)
	// Guidance doubles the work: other settings say nothing.
	must(t, c.get(url+"&preset=guided"), 200, ">2 images, no idea yet how long<")
	must(t, c.get("/dlg/image/"+itoa(src.ID)+"/estimate?size=custom&cw=&ch=9&preset="), 200, `hx-swap-oob="true"></span>`)
}

// Generate image: the same request with other LoRAs, seeds or settings, whatever the preset says today.
func TestRegenerate(t *testing.T) {
	s, st := newTestServer(t)
	fake := &fakeMLX{png: pngBytes(t)}
	s.runner.client = fake
	lora := func(path string, scale float64) config.LoRA { return config.LoRA{Path: path, Scale: scale} }
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen", Steps: 8, LoRAs: []config.LoRA{lora("/a", 1), lora("/b", 0.8)}}, "plain": {Model: "qwen"}}
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "a cook")
	gen := func(cfg string) store.Image {
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID), url.Values{"text": {"a cook"}, "preset": {cfg}, "seeds": {"7"}, "size": {"512x512"}}), 200)
		drain(s)
		imgs, _ := st.Images(p.ID)
		return imgs[0]
	}
	plain, src := gen("plain"), gen("default")
	if body := must(t, c.get("/dlg/image/"+itoa(plain.ID)+"/redraw"), 200, `value="regenerate"`, `name="steps" value=""`,
		`<option value="" data-steps="" data-guidance="" data-negative="">plain (same)</option>`,
		`<fieldset class="plain rloras" data-for=""><span class="hint">No LoRAs.</span></fieldset>`,
		`<fieldset class="plain rloras" data-for="default" hidden disabled><span>LoRAs</span>`); strings.Count(body, `name="lstrength"`) != 1 {
		t.Error("strengths to change only for the model with LoRAs")
	}
	// The slot machine icon: Redraw, a single ticket; Generate image is there too.
	must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)+"&image="+itoa(src.ID)), 200, "/dlg/image/"+itoa(src.ID)+"/redraw?pick=again")
	must(t, c.get("/dlg/image/"+itoa(src.ID)+"/redraw?pick=again"), 200, `value="redraw" checked>`, `name="vary" value="" checked>`, `step="0.05" required autofocus>`, `name="rcount" value="1" min="1" max="50" required aria-label`, `name="sameseed" value="1" checked> Same seed`, "Redraw this picture", "Make this image again", `<dl class="infolist">`, "<dt>Seed</dt>")
	if body := must(t, c.get("/dlg/image/"+itoa(src.ID)+"/redraw"), 200, `value="regenerate">`, `name="lstrength" value="1">`, `name="steps" value="8"`); strings.Contains(body, "order") {
		t.Error("LoRAs in another order")
	}
	if body := must(t, c.get("/dlg/image/"+itoa(src.ID)+"/redraw?pick=settings"), 200, `value="regenerate" checked>`, `name="steps" value="8" autofocus`, `name="lstrength" value="1">`); strings.Contains(body, `required autofocus aria-label="How many images"`) {
		t.Error("two fields focused")
	}
	must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)+"&image="+itoa(src.ID)), 200, `hx-get="/dlg/image/`+itoa(src.ID)+`/redraw?pick=settings"`, ">8 steps</button>")
	must(t, c.get("/dlg/image/"+itoa(src.ID)+"/redraw?pick=lora"), 200, `value="regenerate" checked>`, `data-how="redraw" hidden disabled>`, `data-how="regenerate">`, `name="lstrength" value="1" checked>`,
		`name="rscale" value="1" size="5" inputmode="decimal" autocomplete="off" aria-label="Strength of a" autofocus>`)
	to := "/images/" + itoa(src.ID) + "/again"
	form := func(more ...string) url.Values {
		u := url.Values{"how": {"regenerate"}, "rcount": {"4"}, "sameseed": {"1"}, "steps": {"8"}}
		for i := 0; i < len(more); i += 2 {
			u.Set(more[i], more[i+1])
		}
		return u
	}
	for _, bad := range []url.Values{form(), form("lstrength", "1", "lspread", "x"), form("lstrength", "1", "lspread", "0"), form("lstrength", "1", "rcount", "51"), form("steps", "9"), form("rcount", "1"), form("steps", "x", "rcount", "1")} {
		if rec := c.act(to, bad); rec.Code != 400 {
			t.Errorf("%v: %d", bad, rec.Code)
		}
	}
	if rec := c.act("/images/"+itoa(plain.ID)+"/again", form("lstrength", "1")); rec.Code != 400 {
		t.Errorf("without LoRAs: %d", rec.Code)
	}
	must(t, c.get("/dlg/image/"+itoa(src.ID)+"/estimate?how=regenerate&rcount=4&lstrength=1&lspread=0.1"), 200, `id="est-lora" hx-swap-oob="true">4 images`)

	s.cfg().Presets = map[string]config.Preset{"default": {Model: "other"}}
	fake.reqs = nil
	must(t, c.act(to, form("lstrength", "1", "lspread", "0,05")), 204)
	must(t, c.get("/col/strip?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)), 200, "generate from #"+itoa(src.ID)+", LoRA ×")
	drain(s)
	if len(fake.reqs) != 4 {
		t.Fatalf("%d requests", len(fake.reqs))
	}
	seen := map[string]bool{}
	for _, r := range fake.reqs {
		if r.Model != "qwen" || r.Seed != 7 || r.Size != "512x512" || r.Steps != 8 || r.Prompt != "a cook" || r.Image != "" || len(r.LoRAPaths) != 2 || len(r.LoRAScales) != 2 {
			t.Errorf("%+v", r)
		}
		seen[fmt.Sprint(r.LoRAPaths, r.LoRAScales)] = true
	}
	imgs, _ := st.Images(p.ID)
	got := imgs[0]
	if len(seen) != 4 || got.Origin != "regenerate" || got.SourceImageID.Int64 != src.ID || got.RevisionID != src.RevisionID || len(got.LoRAs) != 2 || got.LoRAs[0].Scale == 1 && got.LoRAs[1].Scale == 0.8 {
		t.Errorf("%d different, %+v", len(seen), got)
	}
	must(t, c.get("/dlg/image/"+itoa(got.ID)+"/info"), 200, "Regenerated from", "image #"+itoa(src.ID))

	// Strengths as typed; with the same ones and seed, nothing new.
	fake.reqs = nil
	typed := func(a, b string) url.Values {
		return url.Values{"how": {"regenerate"}, "rcount": {"1"}, "sameseed": {"1"}, "rlora": {"/a", "/b"}, "rscale": {a, b}, "steps": {"8"}}
	}
	if rec := c.act(to, typed("1", "0.8")); rec.Code != 400 {
		t.Errorf("the same picture: %d", rec.Code)
	}
	if rec := c.act(to, typed("x", "0.8")); rec.Code != 400 {
		t.Errorf("not a strength: %d", rec.Code)
	}
	must(t, c.act(to, typed("1", "0,3")), 204)
	drain(s)
	if len(fake.reqs) != 1 || fmt.Sprint(fake.reqs[0].LoRAPaths, fake.reqs[0].LoRAScales) != "[/a /b] [1 0.3]" {
		t.Errorf("typed: %+v", fake.reqs)
	}

	// Other settings: from the image, not today's preset; new seeds, or the same one.
	fake.reqs = nil
	must(t, c.act(to, url.Values{"how": {"regenerate"}, "rcount": {"1"}, "sameseed": {"1"}, "steps": {"30"}, "guidance": {"4"}, "negative": {"blurry\r\nugly"}}), 204)
	must(t, c.get("/col/strip?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)), 200, "generate from #"+itoa(src.ID)+", 30 steps, guidance 4, negative prompt")
	must(t, c.act(to, url.Values{"how": {"regenerate"}, "rcount": {"3"}, "steps": {"8"}}), 204)
	must(t, c.act("/images/"+itoa(plain.ID)+"/again", url.Values{"how": {"regenerate"}, "rcount": {"2"}}), 204)
	drain(s)
	if len(fake.reqs) != 6 {
		t.Fatalf("%d requests", len(fake.reqs))
	}
	r0 := fake.reqs[0]
	if r0.Seed != 7 || r0.Steps != 30 || r0.GuidanceScale == nil || *r0.GuidanceScale != 4 || r0.NegativePrompt != "blurry\nugly" || r0.Model != "qwen" || len(r0.LoRAPaths) != 2 || r0.LoRAScales[1] != 0.8 {
		t.Errorf("%+v", r0)
	}
	for _, r := range fake.reqs[1:] {
		if r.Seed == 7 || r.GuidanceScale != nil || r.NegativePrompt != "" {
			t.Errorf("%+v", r)
		}
	}
	if fake.reqs[1].Steps != 8 || fake.reqs[4].Steps != 0 || fake.reqs[1].Seed == fake.reqs[2].Seed {
		t.Errorf("%+v", fake.reqs)
	}
	imgs, _ = st.Images(p.ID)
	if m := imgs[5]; m.Steps != 30 || m.NegativePrompt != "blurry\nugly" || m.Seed != 7 {
		t.Errorf("recorded %+v", m)
	}

	// Another model preset: its model and the settings of the form; the image's LoRAs
	// where it has the same ones, else its own, also none.
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen", Steps: 8, LoRAs: []config.LoRA{lora("/a", 1), lora("/b", 0.8)}}, "plain": {Model: "qwen"},
		"other": {Model: "flux", LoRAs: []config.LoRA{lora("/b", 0.5), lora("/a", 0.5)}}}
	fake.reqs = nil
	again := func(img store.Image, name string, more ...string) {
		t.Helper()
		u := url.Values{"how": {"regenerate"}, "rcount": {"1"}, "sameseed": {"1"}, "rpreset": {name}, "steps": {"12"}}
		for i := 0; i < len(more); i += 2 {
			u.Set(more[i], more[i+1])
		}
		must(t, c.act("/images/"+itoa(img.ID)+"/again", u), 204)
	}
	again(src, "plain")
	again(src, "other")
	again(plain, "default")
	if rec := c.act(to, url.Values{"how": {"regenerate"}, "rcount": {"1"}, "rpreset": {"plain"}, "lstrength": {"1"}, "lspread": {"0.1"}}); rec.Code != 400 {
		t.Errorf("strengths of no LoRAs: %d", rec.Code)
	}
	if rec := c.act(to, url.Values{"how": {"regenerate"}, "rcount": {"1"}, "rpreset": {"gone"}}); rec.Code != 400 {
		t.Errorf("a model that is gone: %d", rec.Code)
	}
	drain(s)
	if len(fake.reqs) != 3 {
		t.Fatalf("%d requests", len(fake.reqs))
	}
	// Jobs of one model run together: found by what they are.
	sent := map[string]int{}
	for _, r := range fake.reqs {
		sent[fmt.Sprintln(r.Model, r.LoRAPaths, r.LoRAScales, r.Steps, r.Seed)]++
	}
	for _, want := range []string{"qwen [] [] 12 7\n", "flux [/a /b] [1 0.8] 12 7\n"} {
		if sent[want] == 0 {
			t.Errorf("no %s in %v", want, sent)
		}
	}
	if sent["qwen [/a /b] [1 0.8] 12 7\n"] == 0 {
		t.Errorf("default from plain: %v", sent)
	}
	imgs, _ = st.Images(p.ID)
	byPreset := map[string]store.Image{}
	for _, m := range imgs[:3] {
		byPreset[m.PresetName] = m
	}
	if m := byPreset["plain"]; len(m.LoRAs) != 0 || m.Steps != 12 || m.Model != "qwen" {
		t.Errorf("recorded %+v", m)
	}
	if m := byPreset["other"]; len(m.LoRAs) != 2 || m.Model != "flux" {
		t.Errorf("recorded %+v", m)
	}
}

func (f *fakeMLX) GenerateVideo(ctx context.Context, req mlx.VideoRequest, on func(mlx.Progress), frame func(*mlx.Video, int, []byte) error) (*mlx.Video, error) {
	f.films = append(f.films, req)
	if f.fail != nil {
		return nil, f.fail
	}
	on(mlx.Progress{Stage: "Generating", Step: 1, Total: 8})
	v := &mlx.Video{Width: 32, Height: 16, Frames: req.Frames, FPS: 24, Rate: 16000, Channels: 2}
	for i := range v.Frames {
		if err := frame(v, i, bytes.Repeat([]byte{byte(i), 90, 40}, v.Width*v.Height)); err != nil {
			return nil, err
		}
	}
	v.Sound = make([]byte, v.Rate*4*v.Frames/v.FPS/4*4)
	return v, nil
}

func (f *fakeMLX) GenerateSound(ctx context.Context, req mlx.SoundRequest, on func(mlx.Progress)) ([]byte, error) {
	f.sounds = append(f.sounds, req)
	if f.fail != nil {
		return nil, f.fail
	}
	on(mlx.Progress{Stage: "diffuse", Step: 1, Total: 8})
	pcm := make([]byte, max(req.Seconds*8000*4, f.speech*8000*4, 4000))
	for i := range pcm {
		pcm[i] = byte(i * i / 97 % 50)
	}
	return clip.WAV(pcm, 8000, 2), nil
}
