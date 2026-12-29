package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

func aiServer(t *testing.T) (*Server, *store.Store, *client, *fakeMLX) {
	t.Helper()
	s, st := newTestServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Chat.Model = "chat-model"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	c := newClient(t, s.Handler())
	c.login(t)
	return s, st, c, fake
}

func TestAIImprove(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "A cat.")
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	if body := must(t, c.get("/"+q), 200, `id="aibar"`, `name="request"`); strings.Contains(body, "data-first") {
		t.Error("a prompt with text asks to go wild")
	}
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {"A cat."}, "request": {""}}), 200, "Type what the AI should change.")
	// Asked: the bar shows the job until it runs.
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {"A cat."}, "request": {"at night"}}), 200, "Waiting in the queue", `class="q" title="at night">at night<`, "data-stopjob")
	fake.answer = "A cat at night."
	fake.during = func() {
		must(t, c.get("/col/aibar"+q), 200, "</span> Slop")
	}
	if n := drain(s); n != 1 {
		t.Fatalf("ran %d", n)
	}
	if u := fake.chats[0].Messages[1].Content.(string); !strings.Contains(u, "A cat.") || !strings.Contains(u, "at night") || fake.chats[0].Model != "chat-model" {
		t.Errorf("chat request: %+v", fake.chats[0])
	}
	body := must(t, c.get("/col/aibar"+q), 200, "at night</span>", "Answer ready", "data-review", "Accept and generate", "Discard", "Retry", `class="aiwarn" hidden`)
	if !strings.Contains(body, "<ins") {
		t.Errorf("no diff: %s", body)
	}
	must(t, c.get("/col/prompts?folder="+itoa(f.ID)), 200, `title="An AI answer waits for Accept or Discard">?<`)
	// The text changed meanwhile: the answer says so, against the text of now.
	must(t, c.act("/parts/"+partOf(pid)+"/draft"+q, url.Values{"text": {"A dog."}}), 200)
	must(t, c.get("/col/aibar"+q), 200, `class="aiwarn">Your text changed`, "<del>dog</del>")
	rec := c.act("/parts/"+partOf(pid)+"/ai/accept"+q, url.Values{"text": {"A dog."}})
	must(t, rec, 200, `name="request"`)
	if !strings.Contains(rec.Header().Get("HX-Trigger-After-Swap"), "A cat at night.") || !strings.Contains(rec.Body.String(), "rev3 saved") {
		t.Errorf("settext: %v", rec.Header())
	}
	if _, err := st.GetProposal(p.Part); !errors.Is(err, store.ErrNotFound) {
		t.Error("proposal kept after accept")
	}
	// The unsaved edit became a revision, then the answer.
	vs, _ := st.Revisions(p.Part)
	var got []string
	for _, v := range vs {
		got = append(got, v.Source+": "+v.Text+" ("+v.Note+")")
	}
	if s := strings.Join(got, "; "); s != "ai: A cat at night. (at night); edit: A dog. (); edit: A cat. ()" {
		t.Errorf("revisions after accept: %s", s)
	}
	// Try again and Discard.
	st.SetProposal(p.Part, "x", store.ProposalMeta{Task: "improve", Request: "at night", BaseText: "A cat."})
	must(t, c.act("/parts/"+partOf(pid)+"/ai/retry"+q, nil), 200, "Waiting in the queue")
	drain(s)
	if len(fake.chats) != 2 {
		t.Errorf("retry: %d chats", len(fake.chats))
	}
	must(t, c.act("/parts/"+partOf(pid)+"/ai/discard"+q, nil), 200, `name="request"`)
	if pr, _ := st.Prompt(p.ID); pr.Proposal.Valid {
		t.Error("discard")
	}
}

func TestAIWriteEmptyPrompt(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEmptyPrompt(f.ID)
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {""}, "request": {"lighthouse at night"}}), 200, "lighthouse at night</span>")
	fake.answer = "A lighthouse at night."
	drain(s)
	if u := fake.chats[0].Messages[1].Content.(string); !strings.Contains(u, "lighthouse at night") || !strings.Contains(fake.chats[0].Messages[0].Content.(string), "turn it into one detailed image description") {
		t.Errorf("write request: %+v", fake.chats[0].Messages)
	}
	must(t, c.act("/parts/"+partOf(pid)+"/ai/accept"+q, url.Values{"text": {""}}), 200)
	v, err := st.LatestRevision(p.Part)
	if err != nil || v.Number != 1 || v.Source != "ai" || v.Text != "A lighthouse at night." || v.Note != "lighthouse at night" {
		t.Errorf("v1 from AI: %+v %v", v, err)
	}
}

func TestAIDescribe(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "A cat.")
	img := &store.Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "16x16", Seed: 1}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	if body := must(t, c.get("/"+q), 200, "Describe image"); strings.Contains(body, "data-aifile") {
		t.Error("📎 offered on a prompt with text")
	}
	must(t, c.act("/parts/"+partOf(pid)+"/ai/describe"+q+"&image="+itoa(img.ID), url.Values{"text": {"A cat."}}), 200, "AI describe image")
	fake.answer = "A small grey square."
	var notes []string
	sub, _ := s.hub.subscribe()
	defer s.hub.unsubscribe(sub)
	drain(s)
	for _, e := range sub.drain() {
		if e.Topic == evAI {
			notes = append(notes, e.Data)
		}
	}
	raw, _ := json.Marshal(fake.chats[0].Messages[1])
	if !strings.Contains(string(raw), "data:image/jpeg;base64,") {
		t.Errorf("no image sent: %.200s", raw)
	}
	// The description is a proposal in the same prompt, not a new prompt.
	if ps, _ := st.Prompts(f.ID); len(ps) != 1 || !ps[0].Proposal.Valid {
		t.Fatalf("prompts: %+v", ps)
	}
	if len(notes) != 1 || strings.Contains(notes[0], "error") {
		t.Errorf("ai event: %q", notes)
	}
	must(t, c.get("/col/aibar"+q), 200, "Description of image", "grey")
	// Accept makes it the next revision and puts it into the editor, undoably.
	rec := c.act("/parts/"+partOf(pid)+"/ai/accept"+q, url.Values{"text": {"A cat."}})
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger-After-Swap"), "A small grey square.") {
		t.Errorf("accept: %d %q", rec.Code, rec.Header().Get("HX-Trigger-After-Swap"))
	}
	if pr, _ := st.Prompt(p.ID); pr.Proposal.Valid {
		t.Error("proposal kept after accept")
	}
	if lv, _ := st.LatestRevision(p.Part); lv.Number != 2 || lv.Source != "describe" || lv.Text != "A small grey square." {
		t.Errorf("revision after accept: %+v", lv)
	}

	// An upload, on an empty prompt: a proposal there, Accept makes v1.
	empty, _ := st.CreateEmptyPrompt(f.ID)
	eid := itoa(empty.ID)
	if body := must(t, c.get("/col/aibar?folder="+itoa(f.ID)+"&prompt="+eid), 200, "data-aifile", "data-upload"); strings.Contains(body, "data-first") {
		t.Error("the shortcut of edits in a new prompt")
	}
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, _ := mw.CreateFormFile("file", "holiday.png")
	png.Encode(fw, image.NewGray(image.Rect(0, 0, 40, 30)))
	mw.Close()
	req := httptest.NewRequest("POST", "/parts/"+partOf(eid)+"/ai/describe?folder="+itoa(f.ID)+"&prompt="+eid, &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	must(t, c.upload(req), 200, "AI describe holiday.png")
	ups, _ := os.ReadDir(s.uploadsDir())
	if len(ups) != 1 {
		t.Fatalf("uploads: %d", len(ups))
	}
	fake.answer = "A dark rectangle."
	drain(s)
	if ups, _ := os.ReadDir(s.uploadsDir()); len(ups) != 0 {
		t.Errorf("upload kept after its job: %d", len(ups))
	}
	must(t, c.get("/col/aibar?folder="+itoa(f.ID)+"&prompt="+eid), 200, "Description of upload holiday.png")
	must(t, c.act("/parts/"+partOf(eid)+"/ai/accept?folder="+itoa(f.ID)+"&prompt="+eid, url.Values{"text": {""}}), 200)
	if v, _ := st.LatestRevision(empty.Part); v.Source != "describe" || v.Text != "A dark rectangle." {
		t.Errorf("v1 from describe: %+v", v)
	}
	// Once it has text, it takes no more files.
	b.Reset()
	mw = multipart.NewWriter(&b)
	fw, _ = mw.CreateFormFile("file", "again.png")
	png.Encode(fw, image.NewGray(image.Rect(0, 0, 4, 3)))
	mw.Close()
	req = httptest.NewRequest("POST", "/parts/"+partOf(eid)+"/ai/describe", &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if rec := c.upload(req); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "new, empty prompt") {
		t.Errorf("upload to a prompt with text: %d %s", rec.Code, rec.Body)
	}
	// Not an image.
	empty2, _ := st.CreateEmptyPrompt(f.ID)
	eid = itoa(empty2.ID)
	b.Reset()
	mw = multipart.NewWriter(&b)
	fw, _ = mw.CreateFormFile("file", "notes.txt")
	fw.Write([]byte("hello"))
	mw.Close()
	req = httptest.NewRequest("POST", "/parts/"+partOf(eid)+"/ai/describe", &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if rec := c.upload(req); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not an image") {
		t.Errorf("text file: %d %s", rec.Code, rec.Body)
	}
}

func TestAIFailureAndStop(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "A cat.")
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	sub, _ := s.hub.subscribe()
	defer s.hub.unsubscribe(sub)
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {"A cat."}, "request": {"at night"}}), 200)
	fake.fail = errors.New("503 Service Unavailable: Not enough free memory")
	drain(s)
	var note string
	for _, e := range sub.drain() {
		if e.Topic == evAI {
			note = e.Data
		}
	}
	if !strings.Contains(note, "Not enough free memory") {
		t.Errorf("error note: %q", note)
	}
	if js, _ := st.RecentJobs(5); len(js) == 0 || js[0].State != store.JobFailed {
		t.Errorf("job state: %+v", js)
	}
	must(t, c.get("/col/aibar"+q), 200, `name="request"`)

	// Stop while it writes: no proposal.
	fake.fail = nil
	fake.answer = "A cat at night."
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {"A cat."}, "request": {"at night"}}), 200)
	js, _ := st.QueuedJobs()
	fake.during = func() { must(t, c.act("/jobs/"+itoa(js[0].ID)+"/cancel", nil), 204) }
	drain(s)
	if j, _ := st.Job(js[0].ID); j.State != store.JobCancelled {
		t.Errorf("stopped: %s", j.State)
	}
	if pr, _ := st.Prompt(p.ID); pr.Proposal.Valid {
		t.Error("a stopped job left a proposal")
	}
}

// upload sends a multipart request the way upload.js does (fetch with the
// CSRF header).
func (c *client) upload(req *http.Request) *httptest.ResponseRecorder {
	req.Header.Set("HX-Request", "true")
	req.Header.Set("X-CSRF-Token", c.cookies[csrfCookie])
	req.Header.Set("Origin", "https://"+c.host)
	return c.do(req)
}

func TestReadyRequests(t *testing.T) {
	s, st, c, fake := aiServer(t)
	s.instrDir = t.TempDir()
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "A cat.")
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	must(t, c.get("/"+q), 200, `id="aimenu"`, "Fix contradictions</button>", `data-href="/?settings=requests"`)
	// A broken text is told about and kept in the field, not saved.
	must(t, c.act("/requests?settings=requests", url.Values{"text": {"oops & more"}}), 200, `id="setreq"`, "Line 1: every request starts", "oops &amp; more")
	if body := must(t, c.get("/?settings=requests"), 200); strings.Contains(body, "oops") {
		t.Error("the broken text was saved")
	}
	must(t, c.act("/requests?settings=requests", url.Values{"text": {"# Prompts\n## Day\nMake it day."}}), 200, `id="setreq"`, "Saved.", "## Day")
	must(t, c.get("/?settings=requests"), 200, "## Day\nMake it day.</textarea>")
	must(t, c.get("/?settings=requests"), 200, `name="show" value="1" hx-post="/settings/builtin" hx-trigger="change" hx-swap="none" checked`, "# Fix contradictions")
	s.cfg().HideBuiltin = true
	if body := must(t, c.get("/"+q), 200, "My AI requests"); strings.Contains(body, "Fix contradictions</button>") {
		t.Error("the built-in requests are still in the menu")
	}
	s.cfg().HideBuiltin = false
	must(t, c.get("/"+q), 200, "Fix contradictions</button>")
	must(t, c.act("/requests?settings=requests", url.Values{"text": {"# Prompts\r\n## Night <3\r\nMake it \"night\".\r\nKeep the rest."}}), 200, "Saved.")
	must(t, c.get("/"+q), 200, `Night &lt;3</button>`, "Make it &#34;night&#34;.\nKeep the rest.")
	// Each kind of prompt has its own; those for edits are for the editor.
	e, err := st.CreateEmptyPrompt(f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddSource(e.Part, pngBytes(t), "x.png", 0, store.Lineage{}); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/requests?settings=requests", url.Values{"text": {"# Edits\n## Hat\nAdd a hat.\n# Prompts\n## Night\nAt night."}}), 200)
	eq := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(e.ID)
	if body := must(t, c.get("/"+eq), 200, `data-filledit="Add a hat.">Hat</button>`, ">Upscale</button>"); strings.Contains(body, "data-fillask") || strings.Contains(body, "Night</button>") {
		t.Error("requests for prompts beside an edit")
	}
	if body := must(t, c.get("/"+q), 200, `data-fillask="At night.">Night</button>`); strings.Contains(body, "data-filledit") {
		t.Error("requests for edits beside a prompt")
	}
	// The whole request goes to the model, its first line into titles.
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {"A cat."}, "request": {"Make it night.\r\nKeep the rest."}}), 200, ">Make it night<")
	fake.answer = "A cat at night."
	drain(s)
	if u := fake.chats[0].Messages[1].Content.(string); !strings.Contains(u, "Make it night.\nKeep the rest.") || strings.Contains(u, "\r") {
		t.Errorf("asked: %q", u)
	}
	must(t, c.get("/col/aibar"+q), 200, "Make it night</span>", "Answer ready")
	must(t, c.act("/parts/"+partOf(pid)+"/ai/accept"+q, url.Values{"text": {"A cat."}}), 200)
	if v, _ := st.LatestRevision(p.Part); v.Note != "Make it night" {
		t.Errorf("note %q", v.Note)
	}
}

func TestAINoChange(t *testing.T) {
	_, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "A cat.\nA dog.\n")
	url := "/col/aibar?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	meta := store.ProposalMeta{Task: "improve", Request: "Fix contradictions.\nGo through", BaseText: "A cat.\nA dog.\n"}
	st.SetProposal(p.Part, "A cat.\nA dog.", meta)
	body := must(t, c.get(url), 200, "Fix contradictions</span>", "No changes", "left your prompt exactly as it is", "Retry", "Close</button>")
	if strings.Contains(body, "/ai/accept") || strings.Contains(body, "<del>") {
		t.Errorf("nothing to accept: %s", body)
	}
	// A moved line break is a change, and has to be seen.
	st.SetProposal(p.Part, "A cat. A dog.\n", meta)
	must(t, c.get(url), 200, "Answer ready", "/ai/accept", "↵")
}

// Undo brings back an answer that went: discarded, accepted, or passed over by Generate.
func TestAIUndo(t *testing.T) {
	_, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "A cat.")
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	meta := store.ProposalMeta{Task: "improve", Request: "at night", BaseText: "A cat."}
	restore := func(want int) {
		t.Helper()
		if rec := c.act("/parts/"+partOf(pid)+"/ai/restore", nil); rec.Code != want {
			t.Fatalf("restore: %d %s", rec.Code, rec.Body)
		}
	}
	restore(404)
	st.SetProposal(p.Part, "A cat at night.", meta)
	gen := func(more url.Values) *httptest.ResponseRecorder {
		more.Set("text", "A cat.")
		return c.act("/parts/"+partOf(pid)+"/generate"+q, more)
	}
	// Generate leaves an answer alone that is not beside the text.
	if rec := gen(url.Values{}); rec.Code != 200 || strings.Contains(rec.Header().Get("HX-Trigger"), "aidropped") {
		t.Fatalf("generate: %d %v", rec.Code, rec.Header())
	}
	restore(409)
	for name, act := range map[string]func() *httptest.ResponseRecorder{
		"generate": func() *httptest.ResponseRecorder { return gen(url.Values{"dropai": {"1"}}) },
		"discard":  func() *httptest.ResponseRecorder { return c.act("/parts/"+partOf(pid)+"/ai/discard"+q, nil) },
		"accept": func() *httptest.ResponseRecorder {
			return c.act("/parts/"+partOf(pid)+"/ai/accept"+q, url.Values{"text": {"A cat."}})
		},
	} {
		if rec := act(); rec.Code != 200 || !strings.Contains(rec.Header().Get("HX-Trigger"), "mig:aidropped") {
			t.Fatalf("%s: %d %v", name, rec.Code, rec.Header())
		}
		if _, err := st.GetProposal(p.Part); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s kept it", name)
		}
		restore(204)
		if got, err := st.GetProposal(p.Part); err != nil || got.Text != "A cat at night." || got.Meta != meta {
			t.Errorf("%s: back is %+v %v", name, got, err)
		}
	}
}
