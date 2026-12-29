package webui

// The queue: what waits and runs, as the pages show it, and what is done with it.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

// jobItem is a job as the queue views show it.
type jobItem struct {
	store.Job
	Spec     gen.Spec
	AI       ai.Spec // chat jobs
	Label    string  // the prompt's title or first words
	FolderID int64
	Rev      store.Revision // the one it draws; only in queueView.Prompt and of a prompt with parts, empty if gone
	Part     store.PartID   // of a prompt with several
	Which    string         // that part, or the revision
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
		return sel{Folder: j.FolderID, Prompt: j.PromptID.Int64, Part: j.Part}.URL()
	}
	return "/?queue"
}

// RevLabel names the revision it draws, "" = none.
func (j jobItem) RevLabel() string {
	if j.Rev.ID == 0 {
		return ""
	}
	return j.Rev.Label()
}

// What describes the job: "generate 512x512 seed 7", "redraw #3 at 2048x2048".
func (j jobItem) What() string {
	if j.Lane == store.LaneChat {
		return aiWhat(j.AI)
	}
	sp := j.Spec
	switch sp.Origin {
	case gen.Regenerate:
		if sp.PresetName != "" {
			return fmt.Sprintf("make #%d again with %s", sp.SourceImageID, sp.PresetName)
		}
		if len(sp.LoRAs) > 0 || sp.NoLoRAs || sp.Settings != nil {
			s := fmt.Sprintf("generate from #%d", sp.SourceImageID)
			if sp.Seed != nil {
				s += fmt.Sprintf(", seed %d", *sp.Seed)
			}
			if len(sp.LoRAs) > 0 {
				s += ", LoRA"
			} else if sp.NoLoRAs {
				s += ", no LoRAs"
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
			return fmt.Sprintf("regenerate #%d, seed %d", sp.SourceImageID, *sp.Seed)
		}
		return fmt.Sprintf("regenerate #%d", sp.SourceImageID)
	case gen.Redraw:
		s := fmt.Sprintf("redraw #%d at %s", sp.SourceImageID, sp.Size)
		if sp.PresetName != "" {
			s += " with " + sp.PresetName
		}
		if sp.Seed != nil {
			s += fmt.Sprintf(", seed %d", *sp.Seed)
		}
		return s
	}
	s := sp.PresetName
	if sp.Origin == gen.Edit {
		s = "edit with " + s
	}
	if sp.Size != "" {
		s += " " + sp.Size
	}
	if sp.Voice != "" {
		s += " " + gen.VoiceShort(sp.Voice)
	}
	if len(sp.Audios) > 0 && len(sp.Pictures)+len(sp.Videos) == 0 && sp.Size != "" {
		s += " to a sound"
	}
	if len(sp.Audios) > 0 && sp.Size == "" {
		if sp.Cover != 0 || sp.Voice == "" && sp.Seconds != 0 { // of speech there are no seconds
			s += " as a cover"
		} else {
			s += " with a copied voice"
		}
	}
	if sp.Seconds != 0 {
		s += fmt.Sprintf(" %d s", sp.Seconds)
	}
	if sp.Seed != nil {
		s += fmt.Sprintf(" seed %d", *sp.Seed)
	}
	if o := sp.Override.String(); o != "" {
		s += ", " + o
	}
	return s
}

// queueView is the queue as the status indicator, the queue page and the history show it.
type queueView struct {
	Running []jobItem // an image, a chat job or both, in this order
	Queued  []jobItem
	Recent  []jobItem
	Counts  map[string]int
	Total   int
	Hidden  int // queued jobs beyond what is listed
	Prompt  []jobItem
	Waiting int  // how many of the prompt's are queued
	Older   int  // how many of those draw an older revision than the latest
	Flagged int  // flagged images, shown beside the queue
	Left    int  // images still to make: waiting, and the running one
	Paused  bool // no more images are started
	Pausing bool // but one is still being made
}

// jobItems labels jobs with their prompts (one lookup per prompt).
func (s *Server) jobItems(jobs []store.Job) []jobItem {
	labels, revs := map[int64]store.Prompt{}, map[int64]store.Revision{}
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
				if v, err := s.st.LatestRevision(p.Part); err == nil {
					it.Label = firstWords(v.Text, 60)
				}
			}
			if it.Label == "" {
				it.Label = "#" + strconv.FormatInt(p.ID, 10)
			}
			if p.Parts > 1 { // which one
				if j.Lane != store.LaneChat {
					it.Rev = s.jobRev(it.Spec, revs)
				}
				if it.Part = cmp.Or(it.Rev.PartID, store.PartID(it.AI.PartID)); it.Rev.ID != 0 {
					it.Which = it.Rev.Label()
				} else if q, err := s.st.PromptOfPart(it.Part); err == nil {
					it.Which = "part " + strconv.Itoa(q.PartNumber)
				}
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
	q := &queueView{Paused: s.cfg().Paused}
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
			q.Pausing = q.Paused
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
		revs, latest := map[int64]store.Revision{}, map[store.PartID]int{}
		for _, it := range s.jobItems(jobs) {
			for _, run := range q.Running {
				if it.ID == run.ID {
					it = run
				}
			}
			it.Rev = s.jobRev(it.Spec, revs)
			if it.State == store.JobQueued {
				if s.outdated(it.Rev, latest) {
					q.Older++
				}
				q.Waiting++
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

// jobRev is the revision an image job draws: its own, or that of the image it starts from. seen keeps them by id.
func (s *Server) jobRev(sp gen.Spec, seen map[int64]store.Revision) store.Revision {
	id := sp.RevisionID
	if id == 0 && sp.SourceImageID != 0 {
		if img, err := s.st.Image(sp.SourceImageID); err == nil {
			id = img.RevisionID
		}
	}
	if id == 0 {
		return store.Revision{}
	}
	v, ok := seen[id]
	if !ok {
		v, _ = s.st.Revision(id)
		seen[id] = v
	}
	return v
}

// outdated tells whether a revision is older than the latest of its part. latest keeps the numbers of these.
func (s *Server) outdated(v store.Revision, latest map[store.PartID]int) bool {
	if v.ID == 0 {
		return false
	}
	n, ok := latest[v.PartID]
	if !ok {
		if cur, err := s.st.LatestRevision(v.PartID); err == nil {
			n = cur.Number
		}
		latest[v.PartID] = n
	}
	return v.Number < n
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

// handleQueueList is the list of the queue page, which refreshes itself with it.
func (s *Server) handleQueueList(w http.ResponseWriter, r *http.Request) {
	v := s.baseView(r)
	q, err := s.queue(true, 0)
	if err != nil {
		serverError(w, err)
		return
	}
	v.Queue = q
	s.render(w, http.StatusOK, "queuelist", v)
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

// handleQueuePause pauses (on=1) or resumes making images. The running image is finished,
// Ask AI and the chats go on, and it stays so over a restart.
func (s *Server) handleQueuePause(w http.ResponseWriter, r *http.Request) {
	on := r.PostFormValue("on") == "1"
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error { n.Paused = on; return nil })
	})
	if err != nil {
		fail(w, err)
		return
	}
	s.poke()
	s.hub.notify(event{Topic: evQueue})
	w.WriteHeader(http.StatusNoContent)
}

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

// handlePromptCancelQueued cancels the open prompt's waiting jobs, with older=1
// only those of older revisions than the latest of their part. The running one goes on.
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
	revs, latest := map[int64]store.Revision{}, map[store.PartID]int{}
	var ids []int64
	for _, j := range jobs {
		if j.State != store.JobQueued || j.Lane == store.LaneChat {
			continue
		}
		if older {
			var sp gen.Spec
			_ = json.Unmarshal(j.Params, &sp)
			if !s.outdated(s.jobRev(sp, revs), latest) {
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
