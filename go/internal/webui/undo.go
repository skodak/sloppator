package webui

// Undo of deletes: what was deleted stays parked for a while (store.PurgeUndo).

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

var undoTTL = 10 * time.Minute

// undoList keeps deleted things of one kind restorable for undoTTL. A token holds the
// deletes joined in one notice.
type undoList[T any] struct {
	parked func(T) string // the file of one, as the store names it
	drop   func(T)        // makes its delete final, with the parked files
	mu     sync.Mutex
	items  map[string][]T
}

func (u *undoList[T]) add(ds []T) string {
	token := randomToken()
	u.mu.Lock()
	if u.items == nil {
		u.items = map[string][]T{}
	}
	u.items[token] = ds
	u.mu.Unlock()
	time.AfterFunc(undoTTL, func() { u.forget(token) })
	return token
}

// take ends an Undo and returns what it held, nil when it is too late.
func (u *undoList[T]) take(token string) []T {
	u.mu.Lock()
	defer u.mu.Unlock()
	ds := u.items[token]
	delete(u.items, token)
	return ds
}

// forget makes the deletes of one Undo final.
func (u *undoList[T]) forget(token string) {
	for _, d := range u.take(token) {
		u.drop(d)
	}
}

// forgetAll makes all deletes final (Purge history).
func (u *undoList[T]) forgetAll() {
	u.mu.Lock()
	items := u.items
	u.items = nil
	u.mu.Unlock()
	for _, ds := range items {
		for _, d := range ds {
			u.drop(d)
		}
	}
}

// file is the file of the n-th delete of an Undo, while it can still be undone.
func (u *undoList[T]) file(token string, n int) (string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	ds := u.items[token]
	if n < 0 || n >= len(ds) {
		return "", false
	}
	return u.parked(ds[n]), true
}

// count is how many deletes wait for Undo.
func (u *undoList[T]) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for _, ds := range u.items {
		n += len(ds)
	}
	return n
}

// handleUndoForget is × on a notice: the deletes are final at once, the files too.
func handleUndoForget[T any](u *undoList[T]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u.forget(r.PathValue("token"))
		w.WriteHeader(http.StatusOK) // empties the toast
	}
}

// undoNotice is what the notice of a delete shows.
type undoNotice struct {
	Deleted  int
	Thumbs   []int // indexes of the thumbnails shown
	More     int
	Err      error
	What     string // "image", "video" or "sound"
	Replaced bool   // source media: something else is in their places
}

func newUndoNotice(n int, err error) undoNotice {
	shown := min(n, maxUndoThumbs)
	return undoNotice{Deleted: n, Thumbs: make([]int, shown), More: n - shown, Err: err, What: "image"}
}

// maxUndoThumbs is how many thumbnails the notice of a delete shows; "+N" for the rest.
const maxUndoThumbs = 8

// handleUndoThumb serves a thumbnail of what a notice can bring back, from where it is parked.
func (s *Server) handleUndoThumb(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	n, err := strconv.Atoi(r.PathValue("n"))
	file, ok := s.undo.file(token, n)
	if !ok && err == nil {
		file, ok = s.arcUndo.file(token, n)
	}
	if !ok && err == nil {
		file, ok = s.srcUndo.file(token, n)
	}
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, s.st.ParkedThumb(file))
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	ds := s.undo.take(r.PathValue("token"))
	if ds == nil {
		http.Error(w, "Too late to undo.", http.StatusGone)
		return
	}
	var ferr error
	for _, d := range ds {
		if err := s.st.UndoDelete(d); err != nil && ferr == nil {
			ferr = err
		}
	}
	s.settle()
	s.poke() // their waiting jobs are back
	s.hub.notify(event{Topic: evQueue})
	if ferr != nil {
		fail(w, ferr)
		return
	}
	w.WriteHeader(http.StatusOK) // empties the toast
}
