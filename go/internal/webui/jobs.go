package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

// maxBatch bounds one click, prompts × seeds, against a slip of the finger.
const maxBatch = 10000

// maxCards is how many of a prompt's waiting jobs show over its history.
const maxCards = 6

// jobItem is a job as the queue views show it.
type jobItem struct {
	store.Job
	Spec     gen.Spec
	AI       ai.Spec // chat jobs
	Label    string  // the prompt's title or first words
	FolderID int64
	Rev      int // number of the version it draws; only in queueView.Prompt, 0 if gone
	// Running job only:
	Stage      string
	Step       int
	Total      int
	PreviewURL string
	Partial    string // chat: the answer so far
	LoadPct    int    // its model's load, 0-100; -1 = none or no count
}

// Href is where the job shows: its chat, or its prompt, whose history has it on top.
func (j jobItem) Href() string {
	switch {
	case j.Lane == store.LaneChat && j.AI.ChatID != 0:
		return "/?chat=" + strconv.FormatInt(j.AI.ChatID, 10)
	case j.PromptID.Valid:
		return fmt.Sprintf("/?folder=%d&prompt=%d", j.FolderID, j.PromptID.Int64)
	}
	return "/?queue"
}

// What describes the job: "generate 512x512 seed 7", "redraw #3 at 2048x2048".
func (j jobItem) What() string {
	if j.Lane == store.LaneChat {
		return aiWhat(j.AI)
	}
	sp := j.Spec
	switch sp.Origin {
	case gen.Replay:
		if sp.ConfigName != "" {
			return fmt.Sprintf("make #%d again with %s", sp.SourceImageID, sp.ConfigName)
		}
		if len(sp.LoRAs) > 0 || sp.Settings != nil {
			s := fmt.Sprintf("generate from #%d", sp.SourceImageID)
			if sp.Seed != nil {
				s += fmt.Sprintf(", seed %d", *sp.Seed)
			}
			if len(sp.LoRAs) > 0 {
				s += ", LoRA"
			}
			for _, l := range sp.LoRAs {
				s += " ×" + num(l.Scale)
			}
			if o := sp.Settings; o != nil {
				s += fmt.Sprintf(", %s steps, guidance %s", orOwn(o.Steps > 0, strconv.Itoa(o.Steps)), orOwn(o.GuidanceScale != nil, numPtr(o.GuidanceScale)))
				if o.NegativePrompt != "" {
					s += ", negative prompt"
				}
			}
			return s
		}
		if sp.Seed != nil {
			return fmt.Sprintf("replay #%d, seed %d", sp.SourceImageID, *sp.Seed)
		}
		return fmt.Sprintf("replay #%d", sp.SourceImageID)
	case gen.Upscale:
		s := fmt.Sprintf("redraw #%d at %s", sp.SourceImageID, sp.Size)
		if sp.ConfigName != "" {
			s += " with " + sp.ConfigName
		}
		if sp.Seed != nil {
			s += fmt.Sprintf(", seed %d", *sp.Seed)
		}
		return s
	}
	s := sp.ConfigName
	if sp.Origin == gen.Edit {
		s = fmt.Sprintf("edit #%d with %s", sp.SourceImageID, s)
	}
	if sp.Size != "" {
		s += " " + sp.Size
	}
	if sp.Seed != nil {
		s += fmt.Sprintf(" seed %d", *sp.Seed)
	}
	if o := sp.Override.String(); o != "" {
		s += ", " + o
	}
	return s
}

// queueView is the status indicator and the queue dialog.
type queueView struct {
	Running  []jobItem // an image, a chat job or both, in this order
	Queued   []jobItem
	Recent   []jobItem
	Counts   map[string]int
	Total    int
	Hidden   int // queued jobs beyond what is listed
	Prompt   []jobItem
	Waiting  int // how many of the prompt's are queued, also those not in Prompt
	Older    int // how many of those draw an older revision than the latest
	More     int // how many of them are not in Prompt
	Failures int // recent failures shown
	Flagged  int // flagged images, shown beside the queue
	Left     int // images still to make: waiting, and the running one
}

// jobItems labels jobs with their prompts (one lookup per prompt).
func (s *Server) jobItems(jobs []store.Job) []jobItem {
	labels := map[int64]store.Prompt{}
	out := make([]jobItem, 0, len(jobs))
	for _, j := range jobs {
		it := jobItem{Job: j}
		if j.Lane == store.LaneChat {
			_ = json.Unmarshal(j.Params, &it.AI)
			if it.AI.Task == ai.Chat {
				it.Label = "Chat #" + strconv.FormatInt(it.AI.ChatID, 10)
				if c, err := s.st.Chat(it.AI.ChatID); err == nil && c.Title != "" {
					it.Label = c.Title
				}
			}
		} else {
			_ = json.Unmarshal(j.Params, &it.Spec)
		}
		if j.PromptID.Valid {
			p, ok := labels[j.PromptID.Int64]
			if !ok {
				p, _ = s.st.Prompt(j.PromptID.Int64)
				labels[j.PromptID.Int64] = p
			}
			it.FolderID = p.FolderID
			it.Label = p.Title
			if it.Label == "" {
				if v, err := s.st.LatestVersion(p.ID); err == nil {
					it.Label = firstWords(v.Text, 60)
				}
			}
			if it.Label == "" {
				it.Label = "#" + strconv.FormatInt(p.ID, 10)
			}
		}
		out = append(out, it)
	}
	return out
}

func firstWords(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	cut := strings.LastIndex(s[:n], " ")
	if cut < n/2 {
		cut = n
	}
	return strings.ToValidUTF8(s[:cut], "") + "…" // not half a letter
}

// runningItem is a runner's job with its live progress.
func (s *Server) runningItem(r *runner) *jobItem {
	c := r.current()
	if c == nil {
		return nil
	}
	it := s.jobItems([]store.Job{c.Job})[0]
	it.Stage, it.Step, it.Total, it.Partial = c.Stage, c.Step, c.Total, c.Partial
	it.LoadPct = -1
	if c.Loading {
		it.LoadPct = c.LoadPct
	}
	if c.Previews > 0 {
		it.PreviewURL = fmt.Sprintf("/jobs/%d/preview?n=%d", c.Job.ID, c.Previews)
	}
	return &it
}

// queue loads the queue; full adds the waiting list and recent jobs.
func (s *Server) queue(full bool, promptID int64) (*queueView, error) {
	q := &queueView{}
	for _, r := range []*runner{s.runner, s.chatRunner} {
		if it := s.runningItem(r); it != nil {
			q.Running = append(q.Running, *it)
		}
	}
	var err error
	if q.Counts, err = s.st.QueueCounts(); err != nil {
		return nil, err
	}
	for _, n := range q.Counts {
		q.Total += n
	}
	q.Left = q.Counts[store.LanePriority] + q.Counts[store.LaneBackground]
	for _, r := range q.Running {
		if r.Lane != store.LaneChat {
			q.Left++
		}
	}
	if q.Flagged, err = s.st.FlaggedCount(); err != nil {
		return nil, err
	}
	if promptID != 0 {
		jobs, err := s.st.PromptJobs(promptID)
		if err != nil {
			return nil, err
		}
		revs := map[int64]int{}
		latest := s.latestNumber(promptID)
		for _, it := range s.jobItems(jobs) {
			for _, run := range q.Running {
				if it.ID == run.ID {
					it = run
				}
			}
			it.Rev = s.jobRev(it.Spec, revs)
			if it.State == store.JobQueued {
				if it.Rev != 0 && it.Rev < latest {
					q.Older++
				}
				if q.Waiting++; q.Waiting > maxCards {
					q.More++
					continue
				}
			}
			q.Prompt = append(q.Prompt, it)
		}
	}
	if !full {
		return q, nil
	}
	queued, err := s.st.QueuedJobs()
	if err != nil {
		return nil, err
	}
	if len(queued) > 100 {
		q.Hidden = len(queued) - 100
		queued = queued[:100]
	}
	q.Queued = s.jobItems(queued)
	recent, err := s.st.RecentJobs(20)
	if err != nil {
		return nil, err
	}
	q.Recent = s.jobItems(recent)
	return q, nil
}

// jobRev is the number of the version an image job draws: its own, or that of
// the image it starts from. seen keeps the numbers by version id.
func (s *Server) jobRev(sp gen.Spec, seen map[int64]int) int {
	id := sp.VersionID
	if id == 0 && sp.SourceImageID != 0 {
		if img, err := s.st.Image(sp.SourceImageID); err == nil {
			id = img.VersionID
		}
	}
	if id == 0 {
		return 0
	}
	n, ok := seen[id]
	if !ok {
		if v, err := s.st.Version(id); err == nil {
			n = v.Number
		}
		seen[id] = n
	}
	return n
}

// handleJobPreview serves the running job's latest preview JPEG.
func (s *Server) handleJobPreview(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	c := s.runner.current()
	if c == nil || c.Job.ID != id || len(c.Preview) == 0 {
		http.NotFound(w, r)
		return
	}
	mime := c.Mime
	if mime == "" {
		mime = "image/jpeg"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=60")
	w.Write(c.Preview)
}

// queued tells the page what was queued: a toast, and the queue topic.
func (s *Server) queued(w http.ResponseWriter, n int, lane string) {
	s.poke()
	s.hub.notify(event{Topic: evQueue})
	what := "1 image"
	if n != 1 {
		what = strconv.Itoa(n) + " images"
	}
	if lane == store.LaneBackground {
		what += " in the background"
	}
	trigger(w, "mig:toast", map[string]string{"text": "Queued " + what + "."})
}

// effectiveConfig is the config a prompt generates with.
func (s *Server) effectiveConfig(p store.Prompt) (string, error) {
	if p.ConfigName.Valid {
		return p.ConfigName.String, nil
	}
	name, err := s.st.InheritedConfig(p.ID)
	if name == "" {
		name = s.cfg().DefaultName()
	}
	return name, err
}

// seedsFrom reads the seeds controls: typed seeds win, else count random.
func seedsFrom(r *http.Request) ([]int64, error) {
	seeds, err := gen.ParseSeeds(r.PostFormValue("seeds"))
	if err != nil {
		return nil, err
	}
	if len(seeds) > 0 {
		return seeds, nil
	}
	n, _ := strconv.Atoi(r.PostFormValue("count"))
	n = max(1, min(n, 64))
	for range n {
		seeds = append(seeds, gen.RandomSeed())
	}
	return seeds, nil
}

func sizeFrom(r *http.Request) (string, error) {
	size := strings.TrimSpace(r.FormValue("size"))
	if size == "custom" {
		size = strings.ReplaceAll(strings.TrimSpace(r.FormValue("custom")), "×", "x")
		if size == "" { // two fields of the panel "Make again"
			size = strings.TrimSpace(r.FormValue("cw")) + "x" + strings.TrimSpace(r.FormValue("ch"))
		}
	}
	if size != "" && !config.ValidSize(size) {
		return "", fmt.Errorf("size %q is not WxH, e.g. 768x1344", size)
	}
	return size, nil
}

// overrideFrom reads the settings of the next images; nil when all are empty.
func overrideFrom(form url.Values) (*gen.Override, error) {
	f := func(k string) string { return strings.TrimSpace(form.Get(k)) }
	o := &gen.Override{NegativePrompt: f("negative")}
	var err error
	if o.Steps, err = parseSteps(f("steps")); err != nil {
		return nil, err
	}
	if o.GuidanceScale, err = parseGuidance(f("guidance")); err != nil {
		return nil, err
	}
	paths, scales := form["lora"], form["scale"]
	for i, p := range paths {
		if i >= len(scales) || strings.TrimSpace(scales[i]) == "" {
			continue
		}
		scale, err := number(scales[i])
		if err != nil {
			return nil, fmt.Errorf("strength of the LoRA: %w", err)
		}
		o.LoRAs = append(o.LoRAs, config.LoRA{Path: p, Scale: scale})
	}
	if o.Empty() {
		return nil, nil
	}
	return o, nil
}

// handlePromptGenerate saves the editor text as a version when it differs
// (every image's version is the exact text it was made from), then queues
// one job per seed. With a version it draws that one instead.
func (s *Server) handlePromptGenerate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.Prompt(id)
	if err != nil {
		fail(w, err)
		return
	}
	text := formText(r)
	// An older revision is drawn as it is; the editor's text stays a draft.
	var v store.Version
	if old := r.PostForm.Get("version"); old != "" {
		n, _ := strconv.ParseInt(old, 10, 64)
		if v, err = s.st.Version(n); errors.Is(err, store.ErrNotFound) || err == nil && (v.PromptID != id || v.Number == 0) {
			http.Error(w, "That revision is gone.", http.StatusNotFound)
			return
		} else if err != nil {
			serverError(w, err)
			return
		}
	} else if strings.TrimSpace(text) == "" {
		msg := "Write the prompt first."
		if p.Edits() {
			msg = "Write first what to change."
		}
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	size, err := sizeFrom(r)
	if err != nil {
		fail(w, err)
		return
	}
	seeds, err := seedsFrom(r)
	if err != nil {
		fail(w, err)
		return
	}
	// The config the page shows, even if its own save is still on the way.
	if r.PostForm.Has("config") {
		if err := s.promptConfig(&p, r.PostForm.Get("config")); err != nil {
			fail(w, err)
			return
		}
	}
	cfgName, err := s.effectiveConfig(p)
	if err != nil {
		serverError(w, err)
		return
	}
	preset, err := s.cfg().Preset(cfgName)
	if err != nil {
		fail(w, err)
		return
	}
	over, err := overrideFrom(r.PostForm)
	if err == nil {
		_, err = over.Apply(preset)
	}
	if err != nil {
		http.Error(w, "Settings: "+err.Error()+".", http.StatusBadRequest)
		return
	}
	spec := gen.Spec{ConfigName: cfgName, Override: over, Size: size}
	if p.Edits() {
		base, err := s.st.BaseImage(p)
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Choose the image to edit first.", http.StatusBadRequest)
			return
		} else if err != nil {
			serverError(w, err)
			return
		}
		spec.Origin, spec.SourceImageID = gen.Edit, base.ID
		if size == "" {
			spec.Size = gen.SizeLike(base.Size)
		}
	}
	if v.ID == 0 {
		if v, _, err = s.st.SaveText(id, text, "edit", ""); err != nil {
			fail(w, err)
			return
		}
	}
	// ASAP (ticked by default) is the priority lane; unticked queues
	// behind it, in the background lane with batches.
	lane := store.LaneBackground
	if r.PostFormValue("asap") == "1" {
		lane = store.LanePriority
	}
	var jobs []store.NewJob
	for _, seed := range seeds {
		sp := spec
		sp.VersionID, sp.Seed = v.ID, &seed
		jobs = append(jobs, store.NewJob{PromptID: id, Params: sp})
	}
	alone := false
	if len(jobs) == 1 {
		if alone, err = s.noOtherImages(0); err != nil {
			serverError(w, err)
			return
		}
	}
	ids, err := s.st.Enqueue(lane, jobs)
	if err != nil {
		serverError(w, err)
		return
	}
	s.queued(w, len(jobs), lane)
	if r.PostForm.Get("dropai") == "1" { // generated instead of the answer beside it
		if err := s.dropAI(w, id, store.AskOwn, "Answer discarded."); err != nil {
			serverError(w, err)
			return
		}
		b, _ := json.Marshal(aiNote{Prompt: id})
		s.hub.notify(event{Topic: evAI, Data: string(b)})
	}
	s.settle() // a new version, if the text changed
	if alone { // the page may wait for the result, to show it
		triggerAlso(w, "mig:await", map[string]int64{"job": ids[0]})
	}
	s.section("edstatus")(w, r)
}

// noOtherImages tells whether no image but that of job id is waiting or being made.
func (s *Server) noOtherImages(id int64) (bool, error) {
	queued, err := s.st.QueuedJobs()
	if err != nil {
		return false, err
	}
	running, err := s.st.RunningJobs()
	if err != nil {
		return false, err
	}
	for _, j := range append(queued, running...) {
		if j.ID != id && j.Lane != store.LaneChat {
			return false, nil
		}
	}
	return true, nil
}

// handleJobResult answers a page that waits for its image: the id of the image, 202
// while there is none yet, 204 when there will be none to show by itself: the job
// failed or is gone, or there is other work in the queue.
func (s *Server) handleJobResult(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	w.Header().Set("Cache-Control", "no-store")
	j, err := s.st.Job(id)
	alone := false
	if err == nil {
		alone, err = s.noOtherImages(id)
	}
	switch {
	case err != nil && !errors.Is(err, store.ErrNotFound):
		serverError(w, err)
		return
	case alone && (j.State == store.JobQueued || j.State == store.JobRunning):
		w.WriteHeader(http.StatusAccepted)
		return
	case alone && j.State == store.JobDone && j.PromptID.Valid:
		ims, err := s.st.Images(j.PromptID.Int64)
		if err != nil {
			serverError(w, err)
			return
		}
		for _, img := range ims {
			if img.JobID.Valid && img.JobID.Int64 == id {
				fmt.Fprint(w, img.ID)
				return
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleImageReplay resends an image's stored request, with typed seeds if
// any (else its own seed).
func (s *Server) handleImageReplay(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	if err == nil {
		err = redrawable(img)
	}
	if err != nil {
		fail(w, err)
		return
	}
	seeds, err := gen.ParseSeeds(r.PostFormValue("seeds"))
	if err != nil {
		fail(w, err)
		return
	}
	var jobs []store.NewJob
	if len(seeds) == 0 {
		jobs = append(jobs, store.NewJob{PromptID: img.PromptID, Params: gen.Spec{Origin: gen.Replay, SourceImageID: id}})
	}
	for _, seed := range seeds {
		seed := seed
		jobs = append(jobs, store.NewJob{PromptID: img.PromptID, Params: gen.Spec{Origin: gen.Replay, SourceImageID: id, Seed: &seed}})
	}
	if _, err := s.st.Enqueue(store.LanePriority, jobs); err != nil {
		serverError(w, err)
		return
	}
	s.queued(w, len(jobs), store.LanePriority)
	w.WriteHeader(http.StatusNoContent)
}

func orOwn(ok bool, v string) string {
	if ok {
		return v
	}
	return "model's"
}

func numPtr(f *float64) string {
	if f == nil {
		return ""
	}
	return num(*f)
}

// redrawDialog fills the panel "Make again".
type redrawDialog struct {
	Image    store.Image
	Info     infoDialog    // its details, shown beside the settings
	Guidance string        // of the image, "" = the model's own
	W, H     string        // of the image, to start a custom size from
	Sizes    []redrawSize  // the list, without the image's own
	Pick     string        // what was clicked: "model" and "again" (the strength) get the focus, "lora" and "settings" open Generate image
	Edit     bool          // only Generate image: an edit is not redrawn
	Models   []replayModel // for Generate image: the image's own first
}

// replayModel is an image model to make an image again with, and what choosing it
// puts into the fields of Generate image.
type replayModel struct {
	Name, Label               string // Name "": the image's own request, as it was
	Steps, Guidance, Negative string
	LoRAs                     []loraRow // that it would use, to change their strengths
}

func loraRows(ls []config.LoRA) []loraRow {
	var out []loraRow
	for _, l := range ls {
		out = append(out, loraRow{l.Path, num(l.Scale)})
	}
	return out
}

func imageLoRAs(img store.Image) []config.LoRA {
	var out []config.LoRA
	for _, l := range img.LoRAs {
		out = append(out, config.LoRA{Path: l.Path, Scale: l.Scale})
	}
	return out
}

// replayLoRAs are the LoRAs of img made again with the image model p: the image's,
// with their strengths, when p has the same ones; else p's own.
func replayLoRAs(img store.Image, p config.Preset) []config.LoRA {
	own := imageLoRAs(img)
	paths := func(ls []config.LoRA) []string {
		var out []string
		for _, l := range ls {
			out = append(out, l.Path)
		}
		slices.Sort(out)
		return out
	}
	if slices.Equal(paths(own), paths(p.LoRAs)) {
		return own
	}
	return p.LoRAs
}

// replayModels are the choices of Generate image: the image's own request, then
// every image model, by name.
func replayModels(cfg *config.Config, img store.Image) []replayModel {
	own := imageLoRAs(img)
	out := []replayModel{{Label: img.ConfigName + " (same)", Guidance: numPtr(img.GuidanceScale), Negative: img.NegativePrompt, LoRAs: loraRows(own)}}
	if img.Steps > 0 {
		out[0].Steps = strconv.Itoa(img.Steps)
	}
	names := slices.Sorted(maps.Keys(cfg.Configs))
	for _, name := range names {
		p := cfg.Configs[name]
		m := replayModel{Name: name, Label: name, Guidance: numPtr(p.GuidanceScale), Negative: p.NegativePrompt, LoRAs: loraRows(replayLoRAs(img, p))}
		if p.Steps > 0 {
			m.Steps = strconv.Itoa(p.Steps)
		}
		out = append(out, m)
	}
	return out
}

// redrawSize is a size to redraw in; one of another shape cuts off edges.
type redrawSize struct {
	Size  string
	Crops bool
}

func (s *Server) handleRedrawDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	if err == nil {
		err = againable(img)
	}
	if err != nil {
		fail(w, err)
		return
	}
	info, err := s.imageInfo(img)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	iw, ih, _ := strings.Cut(img.Size, "x")
	var sizes []redrawSize
	for _, size := range s.cfg().SizeList() {
		if size != img.Size {
			sizes = append(sizes, redrawSize{size, !gen.SameShape(size, img.Size)})
		}
	}
	v.Dialog = redrawDialog{Image: img, Info: info, Guidance: numPtr(img.GuidanceScale), W: iw, H: ih, Sizes: sizes, Pick: r.URL.Query().Get("pick"), Edit: img.Origin == gen.Edit,
		Models: replayModels(s.cfg(), img)}
	s.render(w, http.StatusOK, "redrawpanel", v)
}

// redrawSpecs reads the form of the panel "Make again": the images to make from img at
// the chosen size, one for each config (or a row of variations for each).
func (s *Server) redrawSpecs(r *http.Request, img store.Image, vary string) ([]gen.Spec, error) {
	size, err := sizeFrom(r)
	if err != nil {
		return nil, err
	}
	if size == "" {
		size = img.Size
	}
	names := r.Form["config"]
	if len(names) == 0 {
		return nil, errors.New("Tick at least one model.")
	}
	// A single ticket: one redraw, at the strength asked for. Variations: a row of sizes with the
	// image's seed, or of random seeds.
	specs := []gen.Spec{{Size: size}}
	if vary == "" {
		if t := r.Form.Get("strength"); t != "" {
			f, err := number(t)
			if err != nil || f < 0.1 || f > 1 {
				return nil, errors.New("The strength is a number from 0.1 to 1.")
			}
			specs[0].Strength = &f
		}
	} else {
		n, err := strconv.Atoi(r.Form.Get("vcount"))
		if err != nil || n < 2 || n > 20 {
			return nil, errors.New("Make 2 to 20 variations.")
		}
		specs = nil
		switch vary {
		case "size":
			step, err := strconv.Atoi(r.Form.Get("vstep"))
			if err != nil || step < 16 || step > 256 || step%16 != 0 {
				return nil, errors.New("The size step is 16 to 256 pixels, a multiple of 16.")
			}
			for _, sz := range gen.VariationSizes(size, n, step) {
				specs = append(specs, gen.Spec{Size: sz})
			}
		case "seed":
			for range n {
				seed := gen.RandomSeed()
				specs = append(specs, gen.Spec{Size: size, Seed: &seed})
			}
		default:
			return nil, errors.New("Unknown kind of variation.")
		}
	}
	var out []gen.Spec
	for i, name := range names {
		if slices.Contains(names[:i], name) {
			continue
		}
		if name != "" { // "" = the image's own settings
			if _, err := s.cfg().Preset(name); err != nil {
				return nil, err
			}
		}
		for _, sp := range specs { // the same seeds for every model, to compare
			sp.Origin, sp.SourceImageID, sp.ConfigName = gen.Upscale, img.ID, name
			out = append(out, sp)
		}
	}
	return out, nil
}

// generateSpecs reads the other half of the panel "Make again": the request of img from
// scratch once more, with the same seed or new ones, and other LoRAs or settings, or
// with another image model.
func generateSpecs(r *http.Request, img store.Image, cfg *config.Config) ([]gen.Spec, error) {
	n, err := strconv.Atoi(r.Form.Get("rcount"))
	if err != nil || n < 1 || n > 50 {
		return nil, errors.New("Make 1 to 50 images.")
	}
	f := func(k string) string { return strings.TrimSpace(r.Form.Get(k)) }
	var set gen.Settings
	if set.Steps, err = parseSteps(f("steps")); err != nil {
		return nil, err
	}
	if set.GuidanceScale, err = parseGuidance(f("guidance")); err != nil {
		return nil, err
	}
	set.NegativePrompt = strings.ReplaceAll(f("negative"), "\r\n", "\n")
	own, name := imageLoRAs(img), r.Form.Get("rconfig")
	if name != "" {
		if img.Origin == gen.Edit {
			return nil, errors.New("An edit is made again only with its own model.")
		}
		p, err := cfg.Preset(name)
		if err != nil {
			return nil, errors.New("There is no image model " + name + " any more.")
		}
		own = replayLoRAs(img, p)
	}
	settings := &set
	if name == "" && set.Steps == img.Steps && set.NegativePrompt == img.NegativePrompt && sameGuidance(set.GuidanceScale, img.GuidanceScale) {
		settings = nil
	}
	// The strengths as typed, for the LoRAs of the model chosen; none sent: as they are.
	ls := own
	if paths, scales := r.Form["rlora"], r.Form["rscale"]; len(paths) > 0 {
		if len(paths) != len(scales) || len(paths) != len(own) {
			return nil, errors.New("The LoRAs changed meanwhile: open this again.")
		}
		ls = nil
		for i, p := range paths {
			sc, err := number(scales[i])
			if err != nil || p != own[i].Path {
				return nil, errors.New("A LoRA strength must be a number, such as 0.8.")
			}
			ls = append(ls, config.LoRA{Path: p, Scale: sc})
		}
	}
	same := r.Form.Get("sameseed") != ""
	spread := 0.0
	if r.Form.Get("lstrength") != "" {
		if spread, err = number(r.Form.Get("lspread")); err != nil || spread < 0.001 || spread > 1 {
			return nil, errors.New("Change the strengths by 0.001 to 1.")
		}
	}
	shuffle := spread > 0
	if shuffle && len(ls) == 0 {
		return nil, errors.New("There are no LoRAs to change.")
	}
	switch {
	case same && !shuffle && settings == nil && name == "" && slices.Equal(ls, imageLoRAs(img)):
		return nil, errors.New("With the same seed, change something, or it is the same picture again.")
	case same && !shuffle && n > 1:
		return nil, errors.New("With the same seed and LoRAs, every try gives the same picture: make one, or untick Same seed.")
	}
	if name == "" && slices.Equal(ls, imageLoRAs(img)) {
		ls = nil // the image's own
	}
	loras := make([][]config.LoRA, n)
	for i := range loras {
		loras[i] = ls
	}
	if shuffle {
		if ls == nil {
			ls = imageLoRAs(img)
		}
		loras = gen.ShuffleLoRAs(ls, n, spread)
	}
	var out []gen.Spec
	for _, ls := range loras {
		sp := gen.Spec{Origin: gen.Replay, SourceImageID: img.ID, LoRAs: ls, NoLoRAs: name != "" && len(ls) == 0, Settings: settings, ConfigName: name}
		if !same {
			seed := gen.RandomSeed()
			sp.Seed = &seed
		}
		out = append(out, sp)
	}
	return out, nil
}

func sameGuidance(a, b *float64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// handleImageUpscale queues what the panel "Make again" asks for: image-to-image from the
// stored PNG, with the image's own settings or other configs, or a regeneration.
func (s *Server) handleImageUpscale(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	img, err := s.st.Image(id)
	if err == nil {
		if r.Form.Get("how") == "regenerate" {
			err = againable(img)
		} else {
			err = redrawable(img)
		}
	}
	if err != nil {
		fail(w, err)
		return
	}
	var specs []gen.Spec
	if r.Form.Get("how") == "regenerate" {
		specs, err = generateSpecs(r, img, s.cfg())
	} else {
		specs, err = s.redrawSpecs(r, img, r.Form.Get("vary"))
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var jobs []store.NewJob
	for _, sp := range specs {
		jobs = append(jobs, store.NewJob{PromptID: img.PromptID, Params: sp})
	}
	lane := store.LaneBackground
	if r.PostForm.Get("asap") != "" {
		lane = store.LanePriority
	}
	if _, err := s.st.Enqueue(lane, jobs); err != nil {
		serverError(w, err)
		return
	}
	s.queued(w, len(jobs), lane)
	w.WriteHeader(http.StatusNoContent) // the panel stays, for more
}

// estimate is what one kind of variation in the panel "Make again" promises.
type estimate struct{ ID, Text string }

// handleRedrawEstimate answers the panel "Make again" as it is filled in: how many
// images each card makes and how long that took before.
func (s *Server) handleRedrawEstimate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	if err != nil {
		fail(w, err)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	// The numbers of a card not chosen are not sent.
	if r.Form.Get("vcount") == "" {
		r.Form.Set("vcount", "5")
	}
	if r.Form.Get("vstep") == "" {
		r.Form.Set("vstep", "32")
	}
	earlier := map[string][]store.Timing{}
	half := map[string]bool{} // only whole images known: a redraw runs half the steps
	var out []estimate
	for _, vary := range []string{"", "size", "seed"} {
		e := estimate{ID: "est-" + vary}
		specs, err := s.redrawSpecs(r, img, vary)
		if err != nil { // being filled in: say nothing
			out = append(out, e)
			continue
		}
		var total time.Duration
		known := true
		for _, sp := range specs {
			ts, ok := earlier[sp.ConfigName]
			if !ok {
				model, steps, guidance := img.Model, img.Steps, img.GuidanceScale
				if p, ok := s.cfg().Configs[sp.ConfigName]; ok && sp.ConfigName != "" {
					model, steps, guidance = p.Model, p.Steps, p.GuidanceScale
				}
				if ts, err = s.st.Timings(model, steps, guidance, true); err == nil && len(ts) == 0 {
					half[sp.ConfigName] = true
					ts, err = s.st.Timings(model, steps, guidance, false)
				}
				if err != nil {
					serverError(w, err)
					return
				}
				earlier[sp.ConfigName] = ts
			}
			d, ok := gen.Estimate(ts, sp.Size)
			if half[sp.ConfigName] {
				strength := gen.DefaultStrength
				if sp.Strength != nil {
					strength = *sp.Strength
				}
				d = time.Duration(float64(d) * strength)
			}
			known = known && ok
			total += d
		}
		e.Text = promise(len(specs), total, known)
		out = append(out, e)
	}
	{ // from scratch, all the steps, unless it was a redraw itself
		e := estimate{ID: "est-lora"}
		if specs, err := generateSpecs(r, img, s.cfg()); err != nil {
			if r.Form.Get("how") == "regenerate" {
				e.Text = err.Error()
			}
		} else {
			model, steps, guidance := img.Model, img.Steps, img.GuidanceScale
			if o := specs[0].Settings; o != nil {
				steps, guidance = o.Steps, o.GuidanceScale
			}
			if p, err := s.cfg().Preset(specs[0].ConfigName); err == nil && specs[0].ConfigName != "" {
				model = p.Model
			}
			ts, err := s.st.Timings(model, steps, guidance, img.Origin == gen.Upscale)
			if err != nil {
				serverError(w, err)
				return
			}
			d, known := gen.Estimate(ts, img.Size)
			e.Text = promise(len(specs), time.Duration(len(specs))*d, known)
		}
		out = append(out, e)
	}
	v := s.baseView(r)
	v.Dialog = out
	s.render(w, http.StatusOK, "estimates", v)
}

// promise words how many images there will be and how long they take.
func promise(n int, d time.Duration, known bool) string {
	s := "1 image"
	if n != 1 {
		s = strconv.Itoa(n) + " images"
	}
	if known {
		return s + " in " + roughly(d)
	}
	return s + ", no idea yet how long"
}

// roughly words a duration without false precision.
func roughly(d time.Duration) string {
	switch s := d.Seconds(); {
	case s < 2:
		return "about a second"
	case s < 20:
		return fmt.Sprintf("about %.0f seconds", s)
	case s < 90:
		return fmt.Sprintf("about %.0f seconds", math.Round(s/5)*5)
	case s < 90*60:
		return fmt.Sprintf("about %.0f minutes", math.Round(s/60))
	default:
		return fmt.Sprintf("about %.1f hours", s/3600)
	}
}

// ---- queue dialog and actions

func (s *Server) handleQueueDialog(w http.ResponseWriter, r *http.Request) {
	v := s.baseView(r)
	q, err := s.queue(true, 0)
	if err != nil {
		serverError(w, err)
		return
	}
	v.Queue = q
	name := "queuedialog"
	if r.URL.Query().Get("inner") == "1" {
		name = "queuelist"
	}
	s.render(w, http.StatusOK, name, v)
}

func (s *Server) jobAction(do func(id int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if err := do(id); err != nil {
			fail(w, err)
			return
		}
		s.poke()
		s.hub.notify(event{Topic: evQueue})
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleJobCancel stops the running job, or cancels a waiting one with a
// toast that can undo it (the swap of those that do not want it is none).
func (s *Server) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if s.runner.stop(id) || s.chatRunner.stop(id) {
		s.poke()
		s.hub.notify(event{Topic: evQueue})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if j, err := s.st.Job(id); err != nil || j.State != store.JobQueued {
		fail(w, errors.New("that job is not waiting any more"))
		return
	}
	s.cancelWithUndo(w, r, []int64{id})
}

// stopDeleted stops the running jobs that were deleted with their revision,
// prompt or folder: nothing could keep their result.
func (s *Server) stopDeleted() {
	for _, r := range []*runner{s.runner, s.chatRunner} {
		if c := r.current(); c != nil {
			if _, err := s.st.Job(c.Job.ID); errors.Is(err, store.ErrNotFound) {
				r.stop(c.Job.ID)
			}
		}
	}
}

func (s *Server) handleJobRetry(w http.ResponseWriter, r *http.Request) {
	s.jobAction(s.st.RetryJob)(w, r)
}

func (s *Server) handleJobMove(w http.ResponseWriter, r *http.Request) {
	s.jobAction(func(id int64) error {
		return s.st.MoveJob(id, r.PostFormValue("lane"), r.PostFormValue("first") == "1")
	})(w, r)
}

func (s *Server) handleQueueClear(w http.ResponseWriter, r *http.Request) {
	lane := r.PostFormValue("lane")
	if lane != "" && lane != store.LanePriority && lane != store.LaneBackground && lane != store.LaneChat {
		http.Error(w, "No lane "+lane+".", http.StatusBadRequest)
		return
	}
	n, err := s.st.CancelQueued(lane)
	if err != nil {
		serverError(w, err)
		return
	}
	s.cancelled(w, n)
}

// handleQueueHistoryClear forgets the finished jobs.
func (s *Server) handleQueueHistoryClear(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.ClearFinished()
	if err != nil {
		serverError(w, err)
		return
	}
	s.hub.notify(event{Topic: evQueue})
	plural := "s"
	if n == 1 {
		plural = ""
	}
	trigger(w, "mig:toast", map[string]string{"text": fmt.Sprintf("Cleared %d finished job%s.", n, plural)})
	w.WriteHeader(http.StatusNoContent)
}

// latestNumber is the number of a prompt's latest revision, 0 if none.
func (s *Server) latestNumber(promptID int64) int {
	v, err := s.st.LatestVersion(promptID)
	if err != nil {
		return 0
	}
	return v.Number
}

// handlePromptCancelQueued cancels the open prompt's waiting jobs, with older=1
// only those of older revisions than the latest. The running one goes on.
func (s *Server) handlePromptCancelQueued(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	jobs, err := s.st.PromptJobs(id)
	if err != nil {
		serverError(w, err)
		return
	}
	older := r.PostFormValue("older") == "1"
	latest, revs := s.latestNumber(id), map[int64]int{}
	var ids []int64
	for _, j := range jobs {
		if j.State != store.JobQueued || j.Lane == store.LaneChat {
			continue
		}
		if older {
			var sp gen.Spec
			_ = json.Unmarshal(j.Params, &sp)
			if n := s.jobRev(sp, revs); n == 0 || n >= latest {
				continue
			}
		}
		ids = append(ids, j.ID)
	}
	s.cancelWithUndo(w, r, ids)
}

// cancelWithUndo cancels the jobs that still wait and answers with a toast
// that can put them back.
func (s *Server) cancelWithUndo(w http.ResponseWriter, r *http.Request, ids []int64) {
	done, err := s.st.CancelJobs(ids)
	if err != nil {
		serverError(w, err)
		return
	}
	s.hub.notify(event{Topic: evQueue})
	list := make([]string, len(done))
	for i, id := range done {
		list[i] = strconv.FormatInt(id, 10)
	}
	v := s.baseView(r)
	v.Dialog = struct {
		N   int
		IDs string
	}{len(done), strings.Join(list, ",")}
	s.render(w, http.StatusOK, "jobscancelled", v)
}

// handleJobsRequeue puts back what cancelWithUndo cancelled.
func (s *Server) handleJobsRequeue(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	for _, f := range strings.Split(r.PostFormValue("ids"), ",") {
		if id, err := strconv.ParseInt(f, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	n, err := s.st.RequeueJobs(ids)
	if err != nil {
		serverError(w, err)
		return
	}
	s.poke()
	s.hub.notify(event{Topic: evQueue})
	fmt.Fprintf(w, "%d back in the queue.", n)
}

func (s *Server) cancelled(w http.ResponseWriter, n int64) {
	s.hub.notify(event{Topic: evQueue})
	plural := "s"
	if n == 1 {
		plural = ""
	}
	trigger(w, "mig:toast", map[string]string{"text": fmt.Sprintf("Cancelled %d waiting job%s.", n, plural)})
	w.WriteHeader(http.StatusNoContent)
}

// ---- batch

type batchDialog struct {
	FolderID int64
	Path     string
	All      int // prompts with text below
	Sizes    []string
	Error    string
}

func (s *Server) handleBatchDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	path, err := s.st.FolderPath(id)
	if err != nil {
		fail(w, err)
		return
	}
	all, err := s.st.BatchPrompts(id, true)
	if err != nil {
		serverError(w, err)
		return
	}
	d := batchDialog{FolderID: id, Path: path, All: len(all), Sizes: s.cfg().SizeList()}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "batchdialog", v)
}

// handleBatch queues prompts × seeds in the background lane, each prompt
// with its own config and current version.
func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	prompts, err := s.st.BatchPrompts(id, r.PostFormValue("recursive") == "1")
	if err != nil {
		serverError(w, err)
		return
	}
	if len(prompts) == 0 {
		http.Error(w, "No prompts with text match.", http.StatusBadRequest)
		return
	}
	size, err := sizeFrom(r)
	if err != nil {
		fail(w, err)
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("count")))
	if err != nil || n < 1 || n > maxBatch {
		http.Error(w, fmt.Sprintf("Images per prompt: a number from 1 to %d.", maxBatch), http.StatusBadRequest)
		return
	}
	if len(prompts)*n > maxBatch {
		http.Error(w, fmt.Sprintf("That is %d images; one batch is at most %d.", len(prompts)*n, maxBatch), http.StatusBadRequest)
		return
	}
	var jobs []store.NewJob
	for _, p := range prompts {
		cfgName, err := s.effectiveConfig(p.Prompt)
		if err != nil {
			serverError(w, err)
			return
		}
		for range n {
			seed := gen.RandomSeed()
			jobs = append(jobs, store.NewJob{PromptID: p.ID, Params: gen.Spec{VersionID: p.Latest.ID, ConfigName: cfgName, Size: size, Seed: &seed}})
		}
	}
	if _, err := s.st.Enqueue(store.LaneBackground, jobs); err != nil {
		serverError(w, err)
		return
	}
	s.queued(w, len(jobs), store.LaneBackground)
	trigger2(w, "mig:dlgclose")
	w.Header().Set("HX-Reswap", "none")
	w.WriteHeader(http.StatusNoContent)
}

// trigger2 adds an event without detail to HX-Trigger, keeping one already set.
func trigger2(w http.ResponseWriter, name string) { triggerAlso(w, name, nil) }

// triggerAlso is trigger2 with a detail.
func triggerAlso(w http.ResponseWriter, name string, detail any) {
	m := map[string]any{}
	if cur := w.Header().Get("HX-Trigger"); cur != "" {
		_ = json.Unmarshal([]byte(cur), &m)
	}
	m[name] = detail
	w.Header().Set("HX-Trigger", headerJSON(m))
}
