package webui

// The user's own mates (ai.Mate): made and changed on the page a new chat begins with.

import (
	"net/http"

	"github.com/skodak/sloppator/go/internal/ai"
)

// matePanel is the form for one of them. A new one can begin with the text of another.
type matePanel struct {
	ai.Mate
	From []ai.Mate
}

func (s *Server) handleMatePanel(w http.ResponseWriter, r *http.Request) {
	d := matePanel{Mate: ai.Mate{Text: ai.MateSkeleton}}
	if id := r.PathValue("mate"); id != "" {
		m, ok := ai.FindMate(s.instrDir, id)
		if !ok || m.Regular {
			http.Error(w, "There is no such mate.", http.StatusNotFound)
			return
		}
		d.Mate = m
	} else {
		d.From = []ai.Mate{{Name: "Nothing", Text: ai.MateSkeleton}}
		for _, m := range append(ai.Regulars(), ai.Mates(s.instrDir)...) {
			if m.Template() {
				d.From = append(d.From, m)
			}
		}
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "matepanel", v)
}

func (s *Server) handleMateSave(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("mate")
	if m, ok := ai.FindMate(s.instrDir, id); id != "" && (!ok || m.Regular) {
		http.Error(w, "Your mate was deleted meanwhile.", http.StatusNotFound)
		return
	}
	if _, err := ai.SaveMate(s.instrDir, ai.Mate{ID: id, Name: r.PostFormValue("name"), Line: r.PostFormValue("line"), Text: formText(r)}); err != nil {
		fail(w, err)
		return
	}
	trigger2(w, "mig:matesaved")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMateDelete(w http.ResponseWriter, r *http.Request) {
	m, err := ai.DeleteMate(s.instrDir, r.PathValue("mate"))
	if err != nil {
		fail(w, err)
		return
	}
	trigger(w, "mig:mategone", map[string]string{"name": m.Name, "token": s.mateUndo.add([]ai.Mate{m})})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMateUndo(w http.ResponseWriter, r *http.Request) {
	ms := s.mateUndo.take(r.PathValue("token"))
	if ms == nil {
		http.Error(w, "Too late to undo.", http.StatusGone)
		return
	}
	for _, m := range ms {
		if _, err := ai.SaveMate(s.instrDir, m); err != nil {
			fail(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
