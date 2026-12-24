package webui

import (
	"database/sql"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

func (s *Server) handlePromptNew(w http.ResponseWriter, r *http.Request) {
	var p store.Prompt
	frame, _, err := uploaded(w, r) // of the video that a prompt from a chat goes on from
	if err != nil {
		fail(w, err)
		return
	}
	if r.PostFormValue("kind") == store.KindEdit {
		p, err = s.st.CreateEditPrompt(formID(r, "folder"))
	} else if r.PostForm.Has("text") { // a code block of a chat
		text := formText(r)
		if strings.TrimSpace(text) == "" {
			http.Error(w, "There is no text in it.", http.StatusBadRequest)
			return
		}
		s.promptFromChat(w, r, text, frame)
		return
	} else {
		media := config.Image
		if r.PostFormValue("media") == config.Video {
			media = config.Video
		}
		p, err = s.st.CreatePromptFor(formID(r, "folder"), media)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
}

// promptFromChat makes a prompt of a code block and opens it, or with "generate" makes its
// first image or video at once; then the page stays. A video can begin with an image ("start"), or go on
// from a video ("video") with frame, its "frame".
func (s *Server) promptFromChat(w http.ResponseWriter, r *http.Request, text string, frame []byte) {
	media := config.Image
	if r.PostForm.Get("media") == config.Video {
		media = config.Video
	}
	preset := r.PostForm.Get("preset") // "" = that of the folder
	if _, err := s.cfg().Preset(media, preset); preset != "" && err != nil {
		http.Error(w, "There is no such model preset any more.", http.StatusBadRequest)
		return
	}
	size, err := sizeFrom(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	generate := r.PostForm.Get("generate") == "1"
	if media == config.Video && size == "" {
		size = s.videoSize(nil, nil)
	}
	if media == config.Video && generate { // before there is a prompt
		if err := gen.CheckVideo(size, int(formID(r, "seconds"))); err != nil {
			http.Error(w, capitalize(err.Error())+".", http.StatusBadRequest)
			return
		}
	} else if size == "" {
		size = s.cfg().SizeList()[0]
	}
	var before store.Image // the video it goes on from
	at := 0
	if id := formID(r, "video"); id != 0 && media == config.Video {
		if before, frame, at, err = s.frameOf(id, frame, int(formID(r, "frame"))); err != nil {
			fail(w, err)
			return
		}
	}
	p, err := s.st.CreatePromptFromChat(formID(r, "folder"), media, text, formID(r, "message"), int(formID(r, "block")))
	if err == nil {
		err = s.promptPreset(&p, preset)
		if start := formID(r, "start"); err == nil && start != 0 && media == config.Video {
			err = s.startFrom(p.ID, start)
		}
		if err == nil && before.ID != 0 {
			err = s.st.ContinueIn(p.ID, before, frame, at)
		}
		if err != nil {
			_ = s.st.DeletePrompt(p.ID) // just made, for nothing
		}
	}
	if err != nil {
		fail(w, err)
		return
	}
	if !generate {
		s.settle()
		navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
		return
	}
	r.PostForm.Set("size", size)
	r.Form.Set("size", size)
	r.PostForm.Set("asap", "1")
	r.Form.Set("asap", "1")
	r.SetPathValue("id", strconv.FormatInt(p.ID, 10))
	s.handlePromptGenerate(w, r)
	s.hub.notify(event{Topic: evAI, Data: "{}"}) // the chat shows it now
}

// promptPreset stores the preset chosen in the generate bar, if it is not
// the prompt's already.
func (s *Server) promptPreset(p *store.Prompt, name string) error {
	if name == p.PresetName.String {
		return nil
	}
	if _, err := s.cfg().Preset(p.Media, name); name != "" && err != nil {
		return fmt.Errorf("no model preset named %s", name)
	}
	if err := s.st.SetPromptPreset(p.ID, name); err != nil {
		return err
	}
	p.PresetName = sql.NullString{String: name, Valid: name != ""}
	return nil
}

// handlePromptPreset saves the preset and answers with the preset and size
// fields. The size stays as it is chosen.
func (s *Server) handlePromptPreset(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.Prompt(id)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.promptPreset(&p, r.PostFormValue("preset")); err != nil {
		fail(w, err)
		return
	}
	if p.Video() { // the line under a start image says what the model does with it
		trigger2(w, "mig:images")
	}
	s.settle()
	v, err := s.fullView(r)
	if err != nil {
		serverError(w, err)
		return
	}
	if r.PostForm.Has("size") {
		v.setSize(r.PostForm.Get("size"), r.PostForm.Get("custom"))
	}
	if n, err := strconv.Atoi(r.PostForm.Get("seconds")); err == nil {
		v.setSeconds(n)
	}
	v.AdvOOB = true
	s.render(w, http.StatusOK, "runcfgadv", v)
}

// handlePromptUpdate saves the title.
func (s *Server) handlePromptUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.st.UpdatePrompt(id, r.PostFormValue("title")); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	s.section("promptbar")(w, r)
}

// handlePromptDraft autosaves the editor; it answers with the editor status
// line only (never the textarea: its undo stack must survive).
func (s *Server) handlePromptDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := s.st.SaveDraft(id, formText(r)); err != nil {
		fail(w, err)
		return
	}
	s.section("edstatus")(w, r)
}

// handlePromptDiscard drops the draft; the page puts the current text into
// the editor the undoable way (editor.js, mig:settext).
func (s *Server) handlePromptDiscard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	text, err := s.st.DiscardDraft(id)
	if err != nil {
		fail(w, err)
		return
	}
	trigger(w, "mig:settext", map[string]string{"text": text})
	s.section("edstatus")(w, r)
}

// changesView is the editor's text against the current revision.
type changesView struct {
	PromptID int64
	Number   int
	HTML     template.HTML // "" = the same text
}

// handlePromptChanges compares the text as it is in the editor (the saved
// draft can be a moment behind). Whitespace always shows: it counts.
func (s *Server) handlePromptChanges(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	cur, err := s.st.LatestRevision(id)
	if err != nil {
		fail(w, err)
		return
	}
	d := changesView{PromptID: id, Number: cur.Number}
	if text := formText(r); text != cur.Text {
		d.HTML = diffHTML(cur.Text, text, true)
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "changes", v)
}

func (s *Server) handlePromptSave(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, _, err := s.st.SaveText(id, formText(r), "edit", ""); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	s.section("edstatus")(w, r)
}

func (s *Server) handlePromptMovePanel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.Prompt(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.movePanel(w, r, moveTo{Kind: "prompt", Name: promptName(p), Action: "/prompts/" + strconv.FormatInt(id, 10) + "/move"}, p.FolderID)
}

// promptName names a prompt in a dialog.
func promptName(p store.Prompt) string {
	name := "#" + strconv.FormatInt(p.ID, 10)
	if p.Title != "" {
		name += " " + p.Title
	}
	return name
}

// handlePromptMove puts a prompt into a folder: dragged there, at an index, or
// from the dialog, which puts it last and opens it there.
func (s *Server) handlePromptMove(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	folder, open := formID(r, "folder"), r.PostFormValue("open") == "1"
	index, _ := strconv.Atoi(r.PostFormValue("index"))
	if open {
		index = math.MaxInt
	}
	if err := s.st.MovePrompt(id, folder, index); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	if open {
		navigate(w, sel{Folder: folder, Prompt: id})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePromptCopy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.CopyPrompt(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
}

func (s *Server) handlePromptDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.Prompt(id)
	if err != nil {
		fail(w, err)
		return
	}
	revisions, images, err := s.st.PromptContents(id)
	if err != nil {
		serverError(w, err)
		return
	}
	placed, err := s.st.InCollections(store.ByPrompt, id)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = deleteDialog{Kind: "prompt", Name: promptName(p), Action: "/prompts/" + strconv.FormatInt(id, 10) + "/delete",
		Contents: store.Contents{Images: images, Placed: placed}, Revisions: revisions}
	s.render(w, http.StatusOK, "deletedialog", v)
}

func (s *Server) handlePromptDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.Prompt(id)
	if err != nil {
		fail(w, err)
		return
	}
	to := sel{Folder: p.FolderID}
	if p.Edits() || p.Video() { // back to the image it was made from
		if img, err := s.st.StartSource(id); err == nil && img.PromptID != id {
			if from, err := s.st.Prompt(img.PromptID); err == nil {
				to = sel{Folder: from.FolderID, Prompt: from.ID, Image: img.ID}
			}
		}
	}
	if err := s.st.DeletePrompt(id); err != nil {
		fail(w, err)
		return
	}
	s.stopDeleted()
	s.settle()
	navigate(w, to)
}

// revisionDialog confirms deleting one revision of a prompt's text.
type revisionDialog struct {
	ID             int64
	Number, Images int
	Placed         int // images in collections
	Jobs           int // waiting or running
	Current, Only  bool
	Draft          bool // the prompt has unsaved text
}

func (s *Server) handleRevisionDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	rev, err := s.st.Revision(id)
	if err != nil {
		fail(w, err)
		return
	}
	revisions, _, err := s.st.PromptContents(rev.PromptID)
	if err != nil {
		serverError(w, err)
		return
	}
	latest, err := s.st.LatestRevision(rev.PromptID)
	if err != nil {
		serverError(w, err)
		return
	}
	p, err := s.st.Prompt(rev.PromptID)
	if err != nil {
		fail(w, err)
		return
	}
	images, jobs, err := s.st.RevisionContents(id)
	if err != nil {
		serverError(w, err)
		return
	}
	placed, err := s.st.InCollections(store.ByRevision, id)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = revisionDialog{ID: id, Number: rev.Number, Images: images, Placed: placed, Jobs: jobs,
		Current: latest.ID == id, Only: revisions < 2, Draft: p.DraftText.Valid}
	s.render(w, http.StatusOK, "revisiondialog", v)
}

// handleRevisionDelete deletes a revision with its images and reloads the
// page on the prompt (the diff or image shown may have gone with it).
func (s *Server) handleRevisionDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	rev, err := s.st.DeleteRevision(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.stopDeleted()
	p, err := s.st.Prompt(rev.PromptID)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
}
