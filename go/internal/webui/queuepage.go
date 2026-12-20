package webui

import (
	"net/http"

	"github.com/skodak/sloppator/go/internal/store"
)

// The queue as a page, like Settings: what runs and waits now, and the images marked
// to be made again later, which wait until started.
const (
	queueNow    = "now"
	queueMarked = "flagged" // "marked" in code
)

// markedItem is a marked image with the address of it in its prompt.
type markedItem struct {
	store.Image
	URL string
}

// queuePageView loads what the queue page shows.
func (s *Server) queuePageView(v *view) error {
	var err error
	if v.Queue, err = s.queue(true, 0); err != nil {
		return err
	}
	if v.Sel.Queue != queueMarked {
		return nil
	}
	imgs, err := s.st.Marked()
	if err != nil {
		return err
	}
	folders := map[int64]int64{}
	for _, img := range imgs {
		f, ok := folders[img.PromptID]
		if !ok {
			p, err := s.st.Prompt(img.PromptID)
			if err != nil {
				return err
			}
			f, folders[img.PromptID] = p.FolderID, p.FolderID
		}
		v.MarkedImages = append(v.MarkedImages, markedItem{img, sel{Folder: f, Prompt: img.PromptID, Image: img.ID}.URL()})
	}
	return nil
}

// queuePart renders one region of the queue page.
func (s *Server) queuePart(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := s.baseView(r)
		if v.Sel.Queue == "" {
			v.Sel.Queue = queueNow
		}
		if err := s.queuePageView(&v); err != nil {
			serverError(w, err)
			return
		}
		s.render(w, http.StatusOK, name, v)
	}
}

// handleImageMark marks an image to be made again later, or takes the mark away.
// It answers 1 or 0.
func (s *Server) handleImageMark(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	marked, err := s.st.ToggleMark(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.hub.notify(event{Topic: evQueue})
	if marked {
		w.Write([]byte("1"))
	} else {
		w.Write([]byte("0"))
	}
}

// handleMarkedStart queues the marked images with the chosen image model.
func (s *Server) handleMarkedStart(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("config")
	if _, err := s.cfg().Preset(name); err != nil || name == "" {
		http.Error(w, "Choose an image model.", http.StatusBadRequest)
		return
	}
	n, err := s.st.StartMarked(name)
	if err != nil {
		fail(w, err)
		return
	}
	s.queued(w, int(n), store.LaneBackground)
}
