package webui

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// Two pages beside the folders, in place of all to their right: the queue (what
// runs and waits) and the flagged images, in their order, to act on all at once.

// flaggedItem is a flagged image with its prompt.
type flaggedItem struct {
	store.Image
	URL   string
	Title string
}

func (s *Server) flaggedView(v *view) error {
	imgs, err := s.st.Flagged()
	if err != nil {
		return err
	}
	prompts := map[int64]store.Prompt{}
	for _, img := range imgs {
		p, ok := prompts[img.PromptID]
		if !ok {
			if p, err = s.st.Prompt(img.PromptID); err != nil {
				return err
			}
			prompts[img.PromptID] = p
		}
		title := p.Title
		if title == "" {
			title = "#" + strconv.FormatInt(p.ID, 10)
		}
		v.FlaggedImages = append(v.FlaggedImages, flaggedItem{img, sel{Folder: p.FolderID, Prompt: p.ID, Image: img.ID}.URL(), title})
		if img.Origin != "edit" && img.Origin != "start" && !img.Video() {
			v.Remakeable++
		}
	}
	return nil
}

// pageView loads the page of v.Sel, if it is one of these two.
func (s *Server) pageView(v *view) error {
	var err error
	if v.Sel.Queue {
		v.Queue, err = s.queue(true, 0)
	} else if v.Sel.Flagged {
		err = s.flaggedView(v)
	} else if v.Sel.Searching {
		err = s.searchView(v)
	} else if v.Sel.Chats {
		err = s.chatView(v)
	}
	return err
}

// pagePart renders one region of these pages.
func (s *Server) pagePart(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := s.baseView(r)
		if err := s.pageView(&v); err != nil {
			serverError(w, err)
			return
		}
		s.render(w, http.StatusOK, name, v)
	}
}

// handleImageFlag flags an image, or takes the flag away. It answers 1 or 0.
func (s *Server) handleImageFlag(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	on, err := s.st.ToggleFlag(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle() // it is no longer new
	s.hub.notify(event{Topic: evFlags})
	if on {
		w.Write([]byte("1"))
	} else {
		w.Write([]byte("0"))
	}
}

// handleFlagsSet flags the images picked in the history, or takes their flags off.
func (s *Server) handleFlagsSet(w http.ResponseWriter, r *http.Request) {
	ids, on := imageIDs(r), r.PostFormValue("on") == "1"
	if len(ids) == 0 {
		http.Error(w, "Select the images first.", http.StatusBadRequest)
		return
	}
	if err := s.st.SetFlags(ids, on); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	s.hub.notify(event{Topic: evFlags})
	what := "flagged."
	if !on {
		what = "no longer flagged."
	}
	if len(ids) == 1 {
		fmt.Fprintf(w, "1 image %s", what)
	} else {
		fmt.Fprintf(w, "%d images %s", len(ids), what)
	}
}

func (s *Server) handleFlagMove(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PostFormValue("index"))
	if err != nil {
		http.Error(w, "Where to?", http.StatusBadRequest)
		return
	}
	if err := s.st.MoveFlag(formID(r, "image"), index); err != nil {
		fail(w, err)
		return
	}
	s.hub.notify(event{Topic: evFlags})
	w.WriteHeader(http.StatusNoContent)
}

// handleFlagsRemakePanel asks for the model preset to make the flagged images again with.
func (s *Server) handleFlagsRemakePanel(w http.ResponseWriter, r *http.Request) {
	v := s.baseView(r)
	if err := s.flaggedView(&v); err != nil {
		serverError(w, err)
		return
	}
	s.render(w, http.StatusOK, "remake", v)
}

// handleFlagsRemake queues the flagged images again with the chosen model preset,
// and takes their flags away if asked.
func (s *Server) handleFlagsRemake(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("preset")
	if _, err := s.cfg().Preset(config.Image, name); err != nil || name == "" {
		http.Error(w, "Choose a model preset.", http.StatusBadRequest)
		return
	}
	n, err := s.st.MakeFlaggedAgain(name, r.PostFormValue("unflag") == "1")
	if err != nil {
		fail(w, err)
		return
	}
	s.poke()
	s.hub.notify(event{Topic: evQueue})
	s.hub.notify(event{Topic: evFlags})
	what := strconv.FormatInt(n, 10) + " images"
	if n == 1 {
		what = "1 image"
	}
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{
		"mig:toast": map[string]string{"text": "Queued " + what + " in the background." + s.pausedNote()}, "mig:dlgclose": ""}))
	w.WriteHeader(http.StatusNoContent)
}

// handleFlagsClear takes all flags away; the notice has an Undo.
func (s *Server) handleFlagsClear(w http.ResponseWriter, r *http.Request) {
	ids, err := s.st.ClearFlags()
	if err != nil {
		fail(w, err)
		return
	}
	s.hub.notify(event{Topic: evFlags})
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = strconv.FormatInt(id, 10)
	}
	v := s.baseView(r)
	v.Dialog = struct {
		N   int
		IDs string
	}{len(ids), strings.Join(list, ",")}
	s.render(w, http.StatusOK, "unflagged", v)
}

// handleFlagsRestore flags again, in their order, what handleFlagsClear unflagged.
func (s *Server) handleFlagsRestore(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	for _, f := range strings.Split(r.PostFormValue("ids"), ",") {
		if id, err := strconv.ParseInt(f, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	if err := s.st.FlagAgain(ids); err != nil {
		fail(w, err)
		return
	}
	s.hub.notify(event{Topic: evFlags})
	w.Write([]byte("Flagged again."))
}
