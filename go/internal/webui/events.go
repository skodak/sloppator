package webui

// Live updates (mdl-demo's pattern). Every page holds one GET /events stream
// (server-sent events) and nothing runs on a timer in the browser: when
// something changes, the server pushes a hint naming what changed; app.js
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
	"sync"
	"time"

	"github.com/skodak/sloppator/go/internal/store"
)

// Topics.
const (
	evReload  = "reload"  // the page is stale: a new process
	evJob     = "job"     // the running job's progress or preview
	evQueue   = "queue"   // jobs added, reordered, finished, cancelled
	evImages  = "images"  // images saved, deleted or favorited
	evSeen    = "seen"    // new-image counts changed
	evPrompts = "prompts" // folders, prompts or versions changed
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
}

func newHub() *hub { return &hub{subs: map[*subscriber]struct{}{}} }

func (h *hub) subscribe() (*subscriber, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= maxSubscribers {
		return nil, false
	}
	s := &subscriber{pending: map[string]string{}, wake: make(chan struct{}, 1)}
	h.subs[s] = struct{}{}
	return s, true
}

func (h *hub) unsubscribe(s *subscriber) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

// notify queues evs for every subscriber.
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
	if cur.Images != prev.Images || cur.ImagesMax != prev.ImagesMax || cur.Favorites != prev.Favorites {
		evs = append(evs, event{Topic: evImages})
	}
	if cur.Unseen != prev.Unseen {
		evs = append(evs, event{Topic: evSeen})
	}
	if cur.Versions != prev.Versions || cur.Prompts != prev.Prompts || cur.Folders != prev.Folders ||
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
	fmt.Fprint(w, "retry: 2000\n\n")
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

func writeEvent(w io.Writer, e event) {
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Topic, e.Data)
}
