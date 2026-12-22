package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// The runner shows the load of its job's model while the job has no progress of its own.
func TestWatchLoad(t *testing.T) {
	s, _ := newTestServer(t)
	var answer atomic.Value
	answer.Store(`{"loading":[{"id":"qwen","progress":{"phase":"reading_weights","done":5000000000,"total":10000000000,"eta_s":40}}]}`)
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if a := answer.Load().(string); a != "" {
			w.Write([]byte(a))
		} else {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s.cfg().Endpoint = srv.URL
	was := loadEvery
	loadEvery = 5 * time.Millisecond
	defer func() { loadEvery = was }()

	r := s.runner
	r.mu.Lock()
	r.cur = &progress{Stage: "Waiting", Model: "qwen", LoadPct: -1}
	r.mu.Unlock()
	cur := func() progress {
		r.mu.Lock()
		defer r.mu.Unlock()
		return *r.cur
	}
	wait := func(what string, ok func(progress) bool) {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if ok(cur()) {
				return
			}
		}
		t.Fatalf("%s: %+v", what, cur())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.watchLoad(ctx); close(done) }()

	wait("loading", func(c progress) bool { return c.Loading && c.LoadPct == 50 })
	if c := cur(); c.Stage != "Loading the model, 5.0 of 10.0 GB, about 40 s left" {
		t.Errorf("stage %q", c.Stage)
	}
	answer.Store(`{"loading":[]}`)
	wait("loaded", func(c progress) bool { return !c.Loading && c.Stage == "Waiting" && c.LoadPct == -1 })

	// A server without the route is not asked again.
	answer.Store("")
	wait("404", func(progress) bool { return s.noLoadProgress.Load() == srv.URL })
	n := asked.Load()
	time.Sleep(30 * time.Millisecond)
	if asked.Load() != n {
		t.Error("asked again after 404")
	}

	// The job's own progress ends the watch.
	r.mu.Lock()
	r.cur.Step = 1
	r.mu.Unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Error("still watching after the first step")
	}
	cancel()
}
