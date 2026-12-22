package webui

// The queue runners: one goroutine for images and one for chat, each sending
// mlx-serve one request at a time. mlx-serve answers chat between the steps
// of an image, but makes images one after another. When it has no memory for
// both models, the refused job is sent again alone (gate.go). Jobs live in SQLite, so a
// batch survives a restart; a job left running by a stopped process is
// queued again at startup (store.RecoverJobs).
//
// Order of images: lanes priority, background; within a lane, a waiting job on
// the model that ran last goes first (fewer model loads — a hint only: the
// queue cannot see what mlx-serve has loaded). A running job can be
// stopped (stop): its request is dropped, and mlx-serve aborts the render
// when the connection closes.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// jobGap throttles progress events: a preview per denoise step is plenty,
// more would only cost refetches.
var jobGap = 250 * time.Millisecond

type runner struct {
	s      *Server
	client mlxClient
	wake   chan struct{}
	chats  bool // runs the chat lane, else the image lanes
	pass   pass

	mu        sync.Mutex
	cur       *progress // the running job, nil when idle
	stopCur   context.CancelFunc
	stopped   bool // the running job was stopped by the user
	lastModel string
	lastEvent time.Time
}

// progress is what the page shows of the running job.
type progress struct {
	Job      store.Job
	Spec     gen.Spec
	Stage    string
	Step     int
	Total    int
	Preview  []byte
	Mime     string
	Previews int // how many previews so far: the preview URL's cache buster
	Started  time.Time
	AI       ai.Spec // chat jobs
	Partial  string  // chat jobs: the answer so far
	// While its model loads, as /v1/load-progress tells (watchLoad).
	Model    string // the model it runs on, "" until known
	Loading  bool   // Stage says what the load does
	LoadPct  int    // how far, 0-100; -1 = no count
	stageWas string // Stage before the load, to put back
}

func newRunner(s *Server, client mlxClient, g *gate, chats bool) *runner {
	return &runner{s: s, client: client, chats: chats, pass: pass{g: g}, wake: make(chan struct{}, 1)}
}

// poke tells the runner the queue changed.
func (r *runner) poke() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// current returns a copy of the running job's progress, or nil.
func (r *runner) current() *progress {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur == nil {
		return nil
	}
	c := *r.cur
	return &c
}

// stop cancels the running job if it is id; false if id is not running.
func (r *runner) stop(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur == nil || r.cur.Job.ID != id || r.stopCur == nil {
		return false
	}
	r.stopped = true
	r.cur.Stage = "Stopping"
	r.stopCur()
	return true
}

func (r *runner) run(ctx context.Context) {
	for {
		_, ok := r.next()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-r.wake:
				continue
			}
		}
		if r.pass.enter(ctx) != nil {
			return
		}
		if job, ok := r.next(); ok { // again: the queue may have changed meanwhile
			r.runJob(ctx, job)
		}
		r.pass.leave()
		if ctx.Err() != nil {
			return
		}
	}
}

// A job refused even alone is sent again every roomEvery, for roomFor: another
// program (or sloppator) may be using mlx-serve.
var (
	roomEvery = 3 * time.Second
	roomFor   = 30 * time.Minute
)

// fit sends a request, and again, alone, while mlx-serve has no room for its
// model. r.pass holds the place; stage is shown while it waits for the other
// runner.
func (r *runner) fit(ctx context.Context, stage string, send func() error) error {
	err := send()
	if !errors.Is(err, mlx.ErrNoRoom) {
		return err
	}
	old := r.setStage(stage)
	if err := r.pass.enterAlone(ctx); err != nil {
		return err
	}
	r.setStage(old)
	giveUp := time.Now().Add(roomFor)
	for {
		err := send()
		if !errors.Is(err, mlx.ErrNoRoom) || !time.Now().Before(giveUp) {
			return err
		}
		r.setStage("Waiting for memory") // until the answer or its progress comes
		r.pass.leave()                   // the other runner's model may fit
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(roomEvery):
		}
		if err := r.pass.enterAlone(ctx); err != nil {
			return err
		}
	}
}

// setStage changes what the page shows of the running job.
func (r *runner) setStage(stage string) (old string) {
	r.mu.Lock()
	if r.cur != nil {
		old, r.cur.Stage = r.cur.Stage, stage
	}
	r.mu.Unlock()
	r.s.hub.notify(event{Topic: evJob})
	return old
}

// next picks the job to run: the first lane with waiting jobs, preferring
// the model that ran last.
func (r *runner) next() (store.Job, bool) {
	jobs, err := r.s.st.QueuedJobs()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sloppator: queue:", err)
		return store.Job{}, false
	}
	var lane []store.Job
	for _, j := range jobs {
		if (j.Lane == store.LaneChat) != r.chats {
			continue
		}
		if len(lane) > 0 && j.Lane != lane[0].Lane {
			break
		}
		lane = append(lane, j)
	}
	if len(lane) == 0 {
		return store.Job{}, false
	}
	r.mu.Lock()
	last := r.lastModel
	r.mu.Unlock()
	if last != "" {
		for _, j := range lane {
			if r.modelOf(j) == last {
				return j, true
			}
		}
	}
	return lane[0], true
}

// modelOf is the model a waiting image job will use ("" if unknown).
func (r *runner) modelOf(j store.Job) string {
	if j.Lane == store.LaneChat {
		return r.s.cfg().Chat.Model
	}
	var sp gen.Spec
	if json.Unmarshal(j.Params, &sp) != nil {
		return ""
	}
	if sp.SourceImageID != 0 && sp.ConfigName == "" {
		if img, err := r.s.st.Image(sp.SourceImageID); err == nil {
			return img.Model
		}
		return ""
	}
	if p, ok := r.s.cfg().Configs[sp.ConfigName]; ok {
		return p.Model
	}
	return ""
}

func (r *runner) runJob(ctx context.Context, job store.Job) {
	ok, err := r.s.st.StartJob(job.ID)
	if err != nil || !ok {
		return // cancelled meanwhile
	}
	defer r.pass.leave()
	job.State, job.Attempts = store.JobRunning, job.Attempts+1
	var sp gen.Spec
	var as ai.Spec
	if job.Lane == store.LaneChat {
		_ = json.Unmarshal(job.Params, &as)
	} else {
		_ = json.Unmarshal(job.Params, &sp)
	}
	jctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.mu.Lock()
	r.cur = &progress{Job: job, Spec: sp, AI: as, Stage: "Starting", Started: time.Now(), LoadPct: -1}
	if job.Lane == store.LaneChat {
		r.cur.Model = r.s.cfg().Chat.Model
	}
	r.stopCur, r.stopped = cancel, false
	r.mu.Unlock()
	r.s.hub.notify(event{Topic: evQueue}, event{Topic: evJob})
	go r.watchLoad(jctx)

	if job.Lane == store.LaneChat {
		r.runChat(ctx, jctx, job, as)
		return
	}
	img, err := r.generate(jctx, job, sp)
	if ctx.Err() != nil {
		// Shutting down: the job stays running and is queued again at the
		// next start.
		return
	}
	r.mu.Lock()
	stopped := r.stopped
	r.mu.Unlock()
	switch {
	case stopped:
		// Stopped by the user: no image, even if it had just finished.
		if img != nil {
			if d, derr := r.s.st.DeleteImage(img.ID); derr == nil {
				r.s.st.ForgetDeleted(d)
			}
			img = nil
		}
		if ferr := r.s.st.StoppedJob(job.ID); ferr != nil {
			fmt.Fprintln(os.Stderr, "sloppator: stop job:", ferr)
		}
	default:
		if err != nil {
			fmt.Fprintf(os.Stderr, "sloppator: job #%d: %v\n", job.ID, err)
		}
		if ferr := r.s.st.FinishJob(job.ID, err); ferr != nil {
			fmt.Fprintln(os.Stderr, "sloppator: finish job:", ferr)
		}
		if err == nil && img != nil && sp.Then > 0 {
			r.nextTicket(job, sp, img.ID)
		}
	}
	r.mu.Lock()
	r.cur, r.stopCur, r.stopped = nil, nil, false
	if img != nil {
		r.lastModel = img.Model
	}
	r.mu.Unlock()
	r.s.hub.notify(event{Topic: evQueue}, event{Topic: evJob})
	r.s.settle() // the new image
}

// nextTicket queues the following ticket of a redraw, from the image the job made, first in
// its lane: it goes on where it left off.
func (r *runner) nextTicket(job store.Job, sp gen.Spec, from int64) {
	sp.SourceImageID, sp.Then = from, sp.Then-1
	ids, err := r.s.st.Enqueue(job.Lane, []store.NewJob{{PromptID: job.PromptID.Int64, Params: sp}})
	if err == nil {
		err = r.s.st.MoveJob(ids[0], job.Lane, true)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sloppator: next ticket:", err)
	}
}

func (r *runner) generate(ctx context.Context, job store.Job, sp gen.Spec) (*store.Image, error) {
	prep, err := gen.Prepare(r.s.cfg(), r.s.st, sp)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.cur != nil {
		r.cur.Model = prep.Req.Model
	}
	r.mu.Unlock()
	var img *store.Image
	err = r.fit(ctx, "Waiting for the AI", func() (err error) {
		img, err = prep.Run(ctx, r.client, r.s.st, job.ID, true, r.onProgress)
		return err
	})
	return img, err
}

// loadEvery is how often watchLoad asks while the running job has no progress yet.
var loadEvery = 500 * time.Millisecond

// watchLoad shows what mlx-serve's load of the running job's model does, until the job
// has progress of its own (a step, or text) or ends. A server without /v1/load-progress
// is not asked again until its address changes.
func (r *runner) watchLoad(ctx context.Context) {
	t := time.NewTicker(loadEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		r.mu.Lock()
		c := r.cur
		if c == nil {
			r.mu.Unlock()
			return
		}
		model, done := c.Model, c.Step > 0 || c.Partial != ""
		r.mu.Unlock()
		if done {
			r.showLoad(nil)
			return
		}
		endpoint := r.s.cfg().Endpoint
		if model == "" || r.s.noLoadProgress.Load() == endpoint {
			continue
		}
		qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		ls, err := r.s.mlx().LoadProgress(qctx)
		cancel()
		if errors.Is(err, mlx.ErrNoLoadProgress) {
			r.s.noLoadProgress.Store(endpoint)
			continue
		} else if err != nil {
			continue
		}
		var mine *mlx.Loading
		for i := range ls {
			if ls[i].ID == model {
				mine = &ls[i]
			}
		}
		r.showLoad(mine)
	}
}

// showLoad puts a load into the running job's stage, or (nil) the stage it had back.
func (r *runner) showLoad(l *mlx.Loading) {
	r.mu.Lock()
	c := r.cur
	if c == nil || (l == nil && !c.Loading) {
		r.mu.Unlock()
		return
	}
	stage, pct := c.Stage, c.LoadPct
	switch {
	case l != nil:
		if !c.Loading {
			c.stageWas, c.Loading = c.Stage, true
		}
		c.Stage, c.LoadPct = l.Words(), l.Percent()
	case c.Stage != "Stopping":
		c.Stage, c.Loading, c.LoadPct = c.stageWas, false, -1
	default:
		c.Loading, c.LoadPct = false, -1
	}
	changed := stage != c.Stage || pct != c.LoadPct
	r.mu.Unlock()
	if changed {
		r.s.hub.notify(event{Topic: evJob})
	}
}

// onProgress shows the progress of the running image.
func (r *runner) onProgress(p mlx.Progress) {
	r.mu.Lock()
	c := r.cur
	if c == nil {
		r.mu.Unlock()
		return
	}
	c.Stage, c.Step, c.Total = p.Stage, p.Step, p.Total
	c.Loading, c.LoadPct = false, -1 // mlx-serve says itself what it does now
	if strings.EqualFold(p.Stage, "generating") {
		c.Stage = "Sloppifying" // other stages (loading a model) say something useful
	}
	if p.Preview != "" {
		if b, err := base64.StdEncoding.DecodeString(p.Preview); err == nil {
			c.Preview, c.Mime = b, p.Mime
			c.Previews++
		}
	}
	emit := time.Since(r.lastEvent) >= jobGap
	if emit {
		r.lastEvent = time.Now()
	}
	r.mu.Unlock()
	if emit {
		r.s.hub.notify(event{Topic: evJob})
	}
}
