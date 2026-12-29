package webui

import (
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/store"
)

// What Ask AI was asked about prompts, with the answers and what became of them
// (store/asks.go): recorded as answers come, listed on the page of the own requests.

const (
	maxAsked = 300 // questions listed
	maxUses  = 50  // times of one shown
)

func kindOf(sp ai.Spec) string {
	switch {
	case sp.Edit:
		return store.AskEdit
	case sp.Song:
		return store.AskSong
	}
	return store.AskPrompt
}

func (s *Server) askOf(job store.Job, sp ai.Spec) store.Ask {
	return store.Ask{PromptID: job.PromptID, Kind: kindOf(sp), Task: sp.Task, Request: sp.Request, BaseText: sp.BaseText,
		ImageID: sp.ImageID, Model: s.cfg().Chat.Model, Asked: job.Created}
}

// failedAsk records a question that got no answer. That it cannot is only logged, as
// for askOutcome: the record must not stand in the way of the work.
func (s *Server) failedAsk(job store.Job, sp ai.Spec, why error) {
	a := s.askOf(job, sp)
	a.Error, a.Outcome = why.Error(), store.AskFailed
	if _, err := s.st.AddAsk(a); err != nil {
		fmt.Fprintln(term, "sloppator: record of an AI request:", err)
	}
}

func (s *Server) askOutcome(p store.Proposal, outcome string) {
	if err := s.st.SetAskOutcome(p.Meta.AskID, outcome); err != nil {
		fmt.Fprintln(term, "sloppator: record of an AI request:", err)
	}
}

type askUse struct {
	store.Ask
	Diff template.HTML // from the text to the answer
}

// What says what became of the answer.
func (u askUse) What() string {
	switch u.Outcome {
	case store.AskWaiting:
		return "waiting for you"
	case store.AskAccepted:
		if u.Rev != 0 {
			return "accepted as " + store.RevLabel(u.InPart, u.Rev)
		}
		return "accepted"
	case store.AskRetried:
		return "asked again"
	case store.AskOwn:
		return "generated my own text"
	}
	return u.Outcome
}

func (s *Server) handleAskUses(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	asks, err := s.st.AskUses(id, maxUses)
	if err != nil {
		fail(w, err)
		return
	}
	d := struct {
		ID      int64
		Request string
		Uses    []askUse
	}{ID: id, Request: asks[0].Request}
	for _, a := range asks {
		u := askUse{Ask: a}
		if a.Task == ai.Describe || strings.TrimSpace(a.BaseText) == "" {
			u.Diff = template.HTML(template.HTMLEscapeString(a.Answer)) // all of it is new
		} else {
			u.Diff = diffHTML(a.BaseText, a.Answer, sameWords(a.BaseText, a.Answer))
		}
		d.Uses = append(d.Uses, u)
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "askuses", v)
}

// handleAskSave puts a question among the user's own requests: those in the form of the
// page, which may hold changes not saved yet.
func (s *Server) handleAskSave(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	asks, err := s.st.AskUses(id, 1)
	if err != nil {
		fail(w, err)
		return
	}
	d := s.requestsForm()
	if d.Unreadable {
		http.Error(w, d.Error, http.StatusConflict)
		return
	}
	if r.ParseForm() == nil && r.PostForm.Has("text") {
		d.Text = formText(r)
	}
	text, err := ai.AddOwnRequest(d.Text, ai.Spec{Edit: asks[0].Kind == store.AskEdit, Song: asks[0].Kind == store.AskSong}, asks[0].Request)
	if err != nil {
		http.Error(w, capitalize(err.Error())+".", http.StatusBadRequest)
		return
	}
	if err := ai.SaveOwnRequests(s.instrDir, text); err != nil {
		serverError(w, err)
		return
	}
	d.Text, d.Error = text, ""
	say(w, "Saved among your requests.")
	v := s.baseView(r)
	v.Set = &settingsView{Requests: d}
	s.render(w, http.StatusOK, "setreqsaved", v)
}

func (s *Server) handleAskDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	asks, err := s.st.AskUses(id, 1<<30)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = struct {
		ID   int64
		Uses int
	}{id, len(asks)}
	s.render(w, http.StatusOK, "askdelete", v)
}

func (s *Server) handleAskDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	if err := s.st.DeleteAsked(id); err != nil {
		serverError(w, err)
		return
	}
	trigger2(w, "mig:dlgclose")
	w.WriteHeader(http.StatusOK) // the page drops the row; a reload would lose what is typed in the form
}

// ---- suggestions in the Ask field

const maxSuggest = 8

type suggestion struct {
	Text, Line string // Line is the text in one line
	begins     bool   // with what is typed
	uses       int
}

// handleAskSuggest lists the questions asked before that fit the words typed (?q=) into
// the Ask field: in an edit those asked in edits, in a music prompt those about songs, else those about prompts. Ready-made
// requests are not among them, they have their menu: all together were chaos.
func (s *Server) handleAskSuggest(w http.ResponseWriter, r *http.Request) {
	id, _ := pathPart(r)
	p, err := s.st.PromptOfPart(id)
	if err != nil {
		fail(w, err)
		return
	}
	asked, err := s.st.AskedList(maxAsked)
	if err != nil {
		serverError(w, err)
		return
	}
	q := strings.ToLower(strings.Join(strings.Fields(r.URL.Query().Get("q")), " "))
	var out []suggestion
	for _, a := range asked {
		line := strings.Join(strings.Fields(a.Request), " ")
		if low := strings.ToLower(line); a.Kind == p.AskKind() && line != "" && low != q && hasWords(low, q) {
			out = append(out, suggestion{Text: a.Request, Line: line, begins: strings.HasPrefix(low, q), uses: a.Uses})
		}
	}
	slices.SortStableFunc(out, func(a, b suggestion) int { // else the latest first
		if a.begins != b.begins {
			if a.begins {
				return -1
			}
			return 1
		}
		return b.uses - a.uses
	})
	v := s.baseView(r)
	v.Dialog = out[:min(len(out), maxSuggest)]
	s.render(w, http.StatusOK, "asksuggest", v)
}

// hasWords tells whether every word of q begins a word of text.
func hasWords(text, q string) bool {
	for _, w := range strings.Fields(q) {
		if !strings.Contains(" "+text, " "+w) {
			return false
		}
	}
	return true
}
