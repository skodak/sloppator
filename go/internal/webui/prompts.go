package webui

import (
	"cmp"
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
	if text := formText(r); r.PostForm.Has("text") { // a code block of a chat
		if strings.TrimSpace(text) == "" {
			http.Error(w, "There is no text in it.", http.StatusBadRequest)
			return
		}
		s.promptFromChat(w, r, text, frame)
		return
	} else {
		media := config.Image
		if m := r.PostFormValue("media"); m == config.Video || m == config.Audio || m == config.Music || m == config.Speech {
			media = m
		}
		p, err = s.st.CreatePromptFor(formID(r, "folder"), media)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, selOf(p))
}

// promptFromChat makes a prompt of a code block and opens it, or with "generate" makes its
// first image, video or song at once; then the page stays. A video can begin with an image ("start"), or go on
// from a video ("video") with frame, its "frame".
func (s *Server) promptFromChat(w http.ResponseWriter, r *http.Request, text string, frame []byte) {
	media := config.Image
	if m := r.PostForm.Get("media"); m == config.Video || m == config.Music {
		media = m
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
	if media == config.Music && generate { // before there is a prompt
		all, err := s.st.AllFolders()
		if err != nil {
			serverError(w, err)
			return
		}
		inherited, _ := s.folderPreset(foldersByID(all), formID(r, "folder"), media)
		p, err := s.cfg().Preset(media, cmp.Or(preset, inherited))
		if err == nil {
			style, lyrics := gen.SplitSong(text)
			if strings.TrimSpace(style) == "" {
				err = gen.ErrNoStyle
			} else {
				n := gen.SongSeconds(p, lyrics)
				r.PostForm.Set("seconds", strconv.Itoa(n))
				r.Form.Set("seconds", strconv.Itoa(n))
				err = gen.CheckSound(p, n, lyrics)
			}
		}
		if err != nil {
			http.Error(w, capitalize(err.Error())+".", http.StatusBadRequest)
			return
		}
	}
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
	at := int(formID(r, "frame"))
	if id := formID(r, "video"); id != 0 && media == config.Video {
		if before, frame, err = s.frameOf(id, frame, at); err != nil {
			fail(w, err)
			return
		}
	}
	p, err := s.st.CreatePromptFromChat(formID(r, "folder"), media, text, formID(r, "message"), int(formID(r, "block")))
	if err == nil {
		err = s.promptPreset(&p, preset)
		if start := formID(r, "start"); err == nil && start != 0 && media == config.Video {
			_, err = s.st.SourceFromImage(p.Part, start, 0)
		}
		if err == nil && before.ID != 0 {
			_, err = s.st.SourceFromFrame(p.Part, before, frame, at)
		}
		if err == nil { // the text is its first revision already
			err = s.st.NoteSelection(p.Part)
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
	r.SetPathValue("id", p.Part.String())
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
	if p.Video() || p.Listens() { // the marks under a source say what the model does with it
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
	if r.PostForm.Has("voice") {
		v.setVoice(r.PostForm.Get("voice"))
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
	id, ok := pathPart(r)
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

// handlePromptDiscard drops the draft, text and marks; the page puts the current text into
// the editor the undoable way (editor.js, mig:settext).
func (s *Server) handlePromptDiscard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	v, b, err := s.st.Revert(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	trigger(w, "mig:settext", map[string]string{"text": v.Text, "part": id.String()})
	s.offerBack(w, b, "Changes reverted.")
	s.section("edstatus")(w, r)
}

// changesView is the editor's text against the current revision.
type changesView struct {
	PartID  store.PartID
	InPart  int
	Number  int
	HTML    template.HTML // "" = the same text
	Sources []selTile     // changed marks
}

// handlePromptChanges compares the text as it is in the editor (the saved
// draft can be a moment behind). Whitespace always shows: it counts.
func (s *Server) handlePromptChanges(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	cur, err := s.st.LatestRevision(id)
	if err != nil {
		fail(w, err)
		return
	}
	d := changesView{PartID: id, InPart: cur.InPart, Number: cur.Number}
	if text := formText(r); text != cur.Text {
		d.HTML = diffHTML(cur.Text, text, true)
	}
	if cur.Known {
		all, err := s.st.Sources(id)
		if err == nil {
			d.Sources, err = s.selChanges(here(cur.Uses, all), all.Selection(), all)
		}
		if err != nil {
			serverError(w, err)
			return
		}
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "changes", v)
}

func (s *Server) handlePromptSave(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, _, err := s.saveText(r, id); err != nil {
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

// saveText saves what is in the editor as a revision, if it is not the current one.
func (s *Server) saveText(r *http.Request, id store.PartID) (store.Revision, bool, error) {
	return s.st.SaveText(id, formText(r), "edit", "")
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
	navigate(w, selOf(p))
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
		if img, err := s.st.SourceOrigin(p.Part); err == nil && img.PromptID != id {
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
	ID                     int64
	Number, InPart, Images int
	Placed                 int // images in collections
	Jobs                   int // waiting or running
	Current, Only          bool
	Draft                  bool // the prompt has unsaved text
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
	revisions, _, _, err := s.st.PartContents(rev.PartID)
	if err != nil {
		serverError(w, err)
		return
	}
	latest, err := s.st.LatestRevision(rev.PartID)
	if err != nil {
		serverError(w, err)
		return
	}
	p, err := s.st.PromptOfPart(rev.PartID)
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
	v.Dialog = revisionDialog{ID: id, Number: rev.Number, InPart: rev.InPart, Images: images, Placed: placed, Jobs: jobs,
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
	p, err := s.st.PromptOfPart(rev.PartID)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, selOf(p))
}
