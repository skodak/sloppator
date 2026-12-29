package webui

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// busyMLX holds every request until it is let go; with tight memory it has no
// room for a second one, like mlx-serve.
type busyMLX struct {
	png   []byte
	tight bool
	never bool  // not even alone
	big   error // what an image ends with, once let go

	mu      sync.Mutex
	running map[string]int
	log     []string
	hold    map[string]chan struct{}
}

func (f *busyMLX) do(ctx context.Context, what string) error {
	f.mu.Lock()
	if f.never || f.tight && f.running["image"]+f.running["chat"] > 0 {
		f.log = append(f.log, what+" refused")
		f.mu.Unlock()
		return mlx.ErrNoRoom
	}
	f.running[what]++
	f.log = append(f.log, what)
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.running[what]--; f.mu.Unlock() }()
	select {
	case <-f.hold[what]:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *busyMLX) Chat(ctx context.Context, _ mlx.ChatRequest, _ func(string)) (string, error) {
	return "A cat at night.", f.do(ctx, "chat")
}

func (f *busyMLX) GenerateImage(ctx context.Context, _ mlx.ImageRequest, _ func(mlx.Progress)) ([]byte, error) {
	err := f.do(ctx, "image")
	if err == nil {
		err = f.big
	}
	return f.png, err
}

func (f *busyMLX) GenerateVideo(ctx context.Context, _ mlx.VideoRequest, _ func(mlx.Progress), _ func(*mlx.Video, int, []byte) error) (*mlx.Video, error) {
	return nil, f.do(ctx, "video")
}

func (f *busyMLX) GenerateSound(ctx context.Context, _ mlx.SoundRequest, _ func(mlx.Progress)) ([]byte, error) {
	return nil, f.do(ctx, "sound")
}

func (f *busyMLX) seen() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.log, ", ")
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timeout: %s", what)
		}
	}
}

// both starts the runners with two images and then a chat job queued.
func both(t *testing.T, f *busyMLX) (s *Server, st *store.Store, c *client, pid, q string) {
	s, st = newTestServer(t)
	s.cfg().Chat.Model = "chat-model"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}}
	f.png, f.running = pngBytes(t), map[string]int{}
	f.hold = map[string]chan struct{}{"image": make(chan struct{}), "chat": make(chan struct{})}
	s.SetClient(f)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for _, r := range []*runner{s.runner, s.chatRunner} {
		wg.Add(1)
		go func() { defer wg.Done(); r.run(ctx) }()
	}
	t.Cleanup(func() { cancel(); wg.Wait() })
	c = newClient(t, s.Handler())
	c.login(t)
	fo, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, fo.ID, "A cat.")
	pid = itoa(p.ID)
	q = "?folder=" + itoa(fo.ID) + "&prompt=" + pid
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"A cat."}, "seeds": {"1 2"}}), 200)
	until(t, "an image runs", func() bool { return f.seen() != "" })
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {"A cat."}, "request": {"at night"}}), 200)
	return
}

func TestChatBesideImage(t *testing.T) {
	f := &busyMLX{}
	s, st, c, pid, q := both(t, f)
	until(t, "chat beside the image", func() bool { return f.seen() == "image, chat" })
	must(t, c.get("/col/status"), 200, "✨", `title="Queue: 2 images to make, with the running one">`, `</svg></span>2</a>`, `class="qgo" href="/?folder=`)
	if body := must(t, c.get("/?queue"), 200); strings.Count(body, "data-stopjob") != 2 {
		t.Errorf("not both running: %s", body)
	}
	f.hold["chat"] <- struct{}{}
	until(t, "the answer", func() bool { return s.chatRunner.current() == nil })
	must(t, c.get("/col/aibar"+q), 200, "Answer ready")
	if s.runner.current() == nil {
		t.Error("the image stopped")
	}
	close(f.hold["image"])
	until(t, "both images", func() bool { js, _ := st.RecentJobs(9); return len(js) == 3 })
	_ = pid
}

// No room for both: chat waits for the running image, goes before the next.
func TestNoRoomForBoth(t *testing.T) {
	f := &busyMLX{tight: true}
	_, st, c, _, q := both(t, f)
	until(t, "chat waits", func() bool {
		return strings.Contains(c.get("/col/aibar"+q).Body.String(), "Waiting for the image")
	})
	f.hold["image"] <- struct{}{}
	until(t, "chat after the image", func() bool { return f.seen() == "image, chat refused, chat" })
	f.hold["chat"] <- struct{}{}
	until(t, "the next image", func() bool { return f.seen() == "image, chat refused, chat, image" })
	close(f.hold["image"])
	until(t, "all done", func() bool { js, _ := st.RecentJobs(9); return len(js) == 3 })
	js, _ := st.RecentJobs(9)
	for _, j := range js {
		if j.State != store.JobDone {
			t.Errorf("job %d: %s %s", j.ID, j.State, j.Error)
		}
	}
}

// A chat job that waits for its turn can be stopped, and the images go on.
func TestStopWhileWaiting(t *testing.T) {
	f := &busyMLX{tight: true}
	s, st, c, _, q := both(t, f)
	until(t, "chat waits", func() bool {
		return strings.Contains(c.get("/col/aibar"+q).Body.String(), "Waiting for the image")
	})
	id := s.chatRunner.current().Job.ID
	must(t, c.act("/jobs/"+itoa(id)+"/cancel", nil), 204)
	until(t, "stopped", func() bool { j, _ := st.Job(id); return j.State == store.JobCancelled })
	close(f.hold["image"])
	until(t, "both images", func() bool { return f.seen() == "image, chat refused, image" })
}

// tries sets how long refused jobs are sent again, for one test.
func tries(t *testing.T, every, total time.Duration) {
	e, f := roomEvery, roomFor
	roomEvery, roomFor = every, total
	t.Cleanup(func() { roomEvery, roomFor = e, f })
}

// Another program fills mlx-serve: the jobs wait and run when it is done.
func TestRoomLater(t *testing.T) {
	tries(t, time.Millisecond, time.Minute)
	f := &busyMLX{never: true}
	_, st, c, _, q := both(t, f)
	until(t, "chat waits", func() bool {
		return strings.Contains(c.get("/col/aibar"+q).Body.String(), "Waiting for memory")
	})
	until(t, "both keep trying", func() bool {
		return strings.Count(f.seen(), "chat refused") > 3 && strings.Count(f.seen(), "image refused") > 3
	})
	close(f.hold["image"])
	close(f.hold["chat"])
	f.mu.Lock()
	f.never = false
	f.mu.Unlock()
	until(t, "all done", func() bool { js, _ := st.RecentJobs(9); return len(js) == 3 })
	js, _ := st.RecentJobs(9)
	for _, j := range js {
		if j.State != store.JobDone {
			t.Errorf("job %d: %s %s", j.ID, j.State, j.Error)
		}
	}
}

// A model that never fits fails in the end.
func TestNeverFits(t *testing.T) {
	tries(t, time.Millisecond, 0)
	f := &busyMLX{never: true}
	_, st, _, _, _ := both(t, f)
	until(t, "all failed", func() bool { js, _ := st.RecentJobs(9); return len(js) == 3 })
	js, _ := st.RecentJobs(9)
	for _, j := range js {
		if j.State != store.JobFailed || j.Error != mlx.ErrNoRoom.Error() {
			t.Errorf("job %d: %s %q", j.ID, j.State, j.Error)
		}
	}
	if strings.Count(f.seen(), "refused") != 6 {
		t.Errorf("tries: %s", f.seen())
	}
}

// One that ran out of memory on the way is made again, alone, if a chat was in the way, and never more often.
func TestTooBig(t *testing.T) {
	tries(t, time.Millisecond, time.Minute)
	f := &busyMLX{big: tooBigErr{}}
	_, st, _, _, _ := both(t, f)
	until(t, "chat beside the image", func() bool { return f.seen() == "image, chat" })
	close(f.hold["image"])
	until(t, "waits for the chat", func() bool { js, _ := st.RecentJobs(9); return len(js) == 0 && f.seen() == "image, chat" })
	close(f.hold["chat"])
	until(t, "all done", func() bool { js, _ := st.RecentJobs(9); return len(js) == 3 })
	time.Sleep(20 * time.Millisecond)
	if f.seen() != "image, chat, image, image" { // the first twice, the second once
		t.Errorf("tries: %s", f.seen())
	}
	js, _ := st.RecentJobs(9)
	for _, j := range js {
		if failed := j.State == store.JobFailed; failed != (j.Lane != store.LaneChat) {
			t.Errorf("job %d in %s: %s %q", j.ID, j.Lane, j.State, j.Error)
		}
	}
}

type tooBigErr struct{}

func (tooBigErr) Error() string        { return "too big" }
func (tooBigErr) Is(target error) bool { return target == mlx.ErrTooBig || target == mlx.ErrNoRoom }

// Paused, the running image is finished and no other starts; the AI goes on.
func TestPause(t *testing.T) {
	f := &busyMLX{}
	s, st, c, pid, q := both(t, f)
	until(t, "chat beside the image", func() bool { return f.seen() == "image, chat" })
	must(t, c.get("/col/status"), 200, `data-qpause="1"`)
	must(t, c.act("/queue/pause", url.Values{"on": {"1"}}), 204)
	s.cfg().Web.Listen = "" // the test client knows the cookies without a port
	must(t, c.get("/col/status"), 200, `data-qpause="0"`, "pausing…")
	f.hold["image"] <- struct{}{}
	f.hold["chat"] <- struct{}{}
	until(t, "both done", func() bool {
		js, _ := st.RecentJobs(9)
		return len(js) == 2 && s.runner.current() == nil && s.chatRunner.current() == nil
	})
	must(t, c.get("/col/status"), 200, "1 waiting", "<small>paused</small>", "frozen")
	must(t, c.get("/?queue"), 200, "Resume images", "images are paused")

	// More images wait too, a question does not.
	rec := c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"A cat."}, "seeds": {"3"}})
	if must(t, rec, 200); !strings.Contains(rec.Header().Get("HX-Trigger"), "The queue is paused.") {
		t.Error("the notice does not say so")
	}
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {"A cat."}, "request": {"by day"}}), 200)
	f.hold["chat"] <- struct{}{}
	until(t, "the second answer", func() bool { js, _ := st.RecentJobs(9); return len(js) == 3 })
	if f.seen() != "image, chat, chat" {
		t.Error(f.seen())
	}
	must(t, c.act("/queue/pause", url.Values{"on": {"0"}}), 204)
	if s.cfg().Paused {
		t.Error("still paused")
	}
	close(f.hold["image"])
	until(t, "the images", func() bool { js, _ := st.RecentJobs(9); return len(js) == 5 })
}
