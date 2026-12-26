package webui

// Live updates. Every page holds one GET /events stream
// (server-sent events) and nothing runs on a timer in the browser: when
// something changes, the server pushes a hint naming what changed; live.js
// re-dispatches it as "mig:<topic>" on <body>, and regions with
// hx-trigger="mig:<topic> from:body" refetch themselves.
//
// Events are hints, never payload — every fetch they cause is idempotent, so
// coalescing (one pending slot per topic) and dropping on a slow client are
// both safe.
//
// One emitter per fact: what only this process knows (job progress, the
// queue) is emitted where it happens; database content, which another
// process can change too, is emitted only by the watcher below, which compares
// store.Stamp once a second.

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/skodak/sloppator/go/internal/store"
)

const (
	evReload  = "reload"  // the page is stale: a new process
	evJob     = "job"     // the running job's progress or preview
	evQueue   = "queue"   // jobs added, reordered, finished, cancelled
	evImages  = "images"  // images saved, deleted or favorited
	evSeen    = "seen"    // new-image counts changed
	evPrompts = "prompts" // folders, prompts or revisions changed
	evAI      = "ai"      // an AI answer is ready, or failed: aiNote JSON
	evFlags   = "flags"   // images flagged, unflagged or reordered
)

// topicOrder is the order events leave one flush; reload last.
var topicOrder = []string{evJob, evQueue, evImages, evSeen, evPrompts, evAI, evFlags, evReload}

type event struct{ Topic, Data string }

const maxSubscribers = 64

// subscriber is one open /events response; pending holds one slot per topic
// and wake has capacity one, so notify never blocks.
type subscriber struct {
	mu      sync.Mutex
	pending map[string]string
	wake    chan struct{}
	// For a stream of single answers (once): how many had events, and when it was last here; of the hub.
	sent int
	seen time.Time
}

func (s *subscriber) add(e event) {
	s.mu.Lock()
	s.pending[e.Topic] = e.Data
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *subscriber) drain() []event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []event
	for _, t := range topicOrder {
		if d, ok := s.pending[t]; ok {
			out = append(out, event{t, d})
			delete(s.pending, t)
		}
	}
	return out
}

type hub struct {
	mu   sync.Mutex
	subs map[*subscriber]struct{}
	kept map[string]*subscriber // of subs: those for single answers, by the id of the page
}

func newHub() *hub { return &hub{subs: map[*subscriber]struct{}{}, kept: map[string]*subscriber{}} }

func (h *hub) subscribe() (*subscriber, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.add()
}

func (h *hub) add() (*subscriber, bool) {
	for id, s := range h.kept {
		if time.Since(s.seen) > 3*heartbeat {
			delete(h.kept, id)
			delete(h.subs, s)
		}
	}
	if len(h.subs) >= maxSubscribers {
		return nil, false
	}
	s := &subscriber{pending: map[string]string{}, wake: make(chan struct{}, 1)}
	h.subs[s] = struct{}{}
	return s, true
}

// keep is the subscriber of a page that gets single answers. last is the id of the last one it got: when that is not the last
// one sent, or the page is new, it may have missed anything, so it gets all topics.
func (h *hub) keep(id, last string) (*subscriber, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.kept[id]
	if s == nil {
		var ok bool
		if s, ok = h.add(); !ok {
			return nil, false
		}
		h.kept[id] = s
	}
	s.seen = time.Now()
	if s.sent == 0 || last != strconv.Itoa(s.sent) {
		for _, t := range topicOrder {
			if t != evReload {
				s.add(event{Topic: t})
			}
		}
	}
	return s, true
}

func (h *hub) unsubscribe(s *subscriber) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

func (h *hub) notify(evs ...event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		for _, e := range evs {
			s.add(e)
		}
	}
}

// watcher turns database changes made by anyone (this process or another)
// into events.
type watcher struct {
	mu    sync.Mutex // one pass at a time: the ticker's and settle's
	hub   *hub
	stamp func() (store.Stamp, error)
	last  store.Stamp
}

func newWatcher(h *hub, stamp func() (store.Stamp, error)) *watcher {
	w := &watcher{hub: h, stamp: stamp}
	w.last, _ = stamp()
	return w
}

// tick is one comparison pass. Handlers call it right after a change
// (settle), so their own page and other tabs hear about it at once, and the
// next timed pass finds nothing new: one event per change.
func (w *watcher) tick() {
	w.mu.Lock()
	defer w.mu.Unlock()
	cur, err := w.stamp()
	if err != nil {
		return
	}
	prev := w.last
	w.last = cur
	var evs []event
	if cur.Images != prev.Images || cur.ImagesMax != prev.ImagesMax || cur.Favorites != prev.Favorites ||
		cur.Sources != prev.Sources || cur.SourcesMax != prev.SourcesMax {
		evs = append(evs, event{Topic: evImages})
	}
	if cur.Unseen != prev.Unseen {
		evs = append(evs, event{Topic: evSeen})
	}
	if cur.Revisions != prev.Revisions || cur.Prompts != prev.Prompts || cur.Folders != prev.Folders ||
		cur.PromptsEdited != prev.PromptsEdited || cur.FoldersEdited != prev.FoldersEdited ||
		cur.Collections != prev.Collections || cur.CollectionsEdited != prev.CollectionsEdited ||
		cur.Archives != prev.Archives || cur.ArchivesEdited != prev.ArchivesEdited {
		evs = append(evs, event{Topic: evPrompts})
	}
	if len(evs) > 0 {
		w.hub.notify(evs...)
	}
}

func (w *watcher) run(stop <-chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			w.tick()
		}
	}
}

// heartbeat keeps an idle stream alive through the proxy.
var heartbeat = 20 * time.Second

// handleEvents is the push channel. The page sends the epoch it was rendered
// by; a different one means a new process, and the first event says reload.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if id := r.URL.Query().Get("once"); id != "" {
		s.handleNextEvents(w, r, id)
		return
	}
	sub, ok := s.hub.subscribe()
	if !ok {
		http.Error(w, "too many event streams open", http.StatusServiceUnavailable)
		return
	}
	defer s.hub.unsubscribe(sub)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	fmt.Fprint(w, "retry: 2000\nevent: hello\ndata:\n\n") // hello: that events come through at all, see stream.js
	if r.URL.Query().Get("e") != s.epoch {
		writeEvent(w, event{evReload, "epoch"})
	}
	if rc.Flush() != nil {
		return
	}
	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			fmt.Fprint(w, ": ping\n\n")
		case <-sub.wake:
			for _, e := range sub.drain() {
				writeEvent(w, e)
			}
		}
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if rc.Flush() != nil {
			return
		}
	}
}

// handleNextEvents answers with the next events and ends, for a page behind a proxy that holds the stream back (stream.js).
func (s *Server) handleNextEvents(w http.ResponseWriter, r *http.Request, page string) {
	if len(page) > 64 {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	sub, ok := s.hub.keep(page, r.Header.Get("Last-Event-ID"))
	if !ok {
		http.Error(w, "too many event streams open", http.StatusServiceUnavailable)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	var evs []event
	if r.URL.Query().Get("e") != s.epoch {
		evs = []event{{evReload, "epoch"}}
	}
	end := time.After(heartbeat)
	for len(evs) == 0 {
		select {
		case <-r.Context().Done():
			return
		case <-end:
			fmt.Fprint(w, "retry: 100\n\n")
			return
		case <-sub.wake:
			time.Sleep(50 * time.Millisecond) // most come in twos and threes
			evs = sub.drain()
		}
	}
	s.hub.mu.Lock()
	sub.sent++
	sub.seen = time.Now()
	sent := sub.sent
	s.hub.mu.Unlock()
	fmt.Fprintf(w, "retry: 100\nid: %d\n", sent) // the browser tells the id when it asks again
	for _, e := range evs {
		writeEvent(w, e)
	}
}

func writeEvent(w io.Writer, e event) {
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Topic, e.Data)
}
