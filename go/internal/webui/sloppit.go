package webui

// The slop pit: the new images in a row under the history, and going from one to the next (sloppit.js).

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/store"
)

// maxNewTiles caps the row, also when it is expanded: they are the oldest ones, and the
// next come as these are looked at.
const maxNewTiles = 200

// newTile is an image of the row.
type newTile struct {
	store.NewImage
	URL string
}

func newImageURL(n store.NewImage) string {
	return sel{Folder: n.FolderID, Prompt: n.PromptID, Image: n.ID}.URL()
}

func (s *Server) loadNew(v *view) error {
	list, err := s.st.NewImages(maxNewTiles)
	for _, n := range list {
		v.New = append(v.New, newTile{n, newImageURL(n)})
	}
	return err
}

func (s *Server) handleSlopPit(w http.ResponseWriter, r *http.Request) {
	v := s.baseView(r)
	var err error
	if v.Unseen, err = s.st.UnseenTotal(); err == nil {
		err = s.loadNew(&v)
	}
	if err != nil {
		serverError(w, err)
		return
	}
	s.render(w, http.StatusOK, "sloppit", v)
}

// handleNewNext answers with the address of the next new image after "after", or of the
// image "id". 204: there is none.
func (s *Server) handleNewNext(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	num := func(k string) int64 { n, _ := strconv.ParseInt(q.Get(k), 10, 64); return n }
	var n store.NewImage
	var err error
	if q.Has("id") {
		n, err = s.st.ImagePlace(num("id"))
	} else {
		n, err = s.st.NextNewImage(num("after"))
	}
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case errors.Is(err, store.ErrNotFound):
		w.WriteHeader(http.StatusNoContent)
	case err != nil:
		serverError(w, err)
	default:
		w.Write([]byte(newImageURL(n)))
	}
}

// handleNewSeen marks all new images as seen; the notice has an Undo.
func (s *Server) handleNewSeen(w http.ResponseWriter, r *http.Request) {
	ids, err := s.st.MarkAllSeen()
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	s.hub.notify(event{Topic: evImages}) // their marks in the history
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = strconv.FormatInt(id, 10)
	}
	v := s.baseView(r)
	v.Dialog = struct {
		N   int
		IDs string
	}{len(ids), strings.Join(list, ",")}
	s.render(w, http.StatusOK, "allseen", v)
}

func (s *Server) handleNewRestore(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	for _, f := range strings.Split(r.PostFormValue("ids"), ",") {
		if id, err := strconv.ParseInt(f, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	if err := s.st.MarkNew(ids); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	s.hub.notify(event{Topic: evImages})
	w.Write([]byte("Fresh again."))
}
