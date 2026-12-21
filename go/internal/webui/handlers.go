package webui

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/skodak/sloppator/go/internal/store"
)

// Conventions. Actions answer in one of three ways:
//   - a fragment to swap (the column the user acted in);
//   - HX-Location / HX-Redirect when the selection changes (new, copy, delete);
//   - 204 plus HX-Trigger for what only the page script does (close a dialog,
//     put text in the editor).
// Every change then calls settle(), so the other columns and other tabs
// refresh through the event stream. Errors are plain-text 4xx: app.js shows
// them in the toast.

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func formID(r *http.Request, key string) int64 {
	id, _ := strconv.ParseInt(r.PostFormValue(key), 10, 64)
	return max(id, 0)
}

// formText reads editor text: \r\n becomes \n (browsers submit \r\n), the
// one conversion text ever gets.
func formText(r *http.Request) string {
	return strings.ReplaceAll(r.PostFormValue("text"), "\r\n", "\n")
}

// fail answers an action error: not-found as 404, the rest as 400, with a
// message the toast shows.
func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, "It is not there any more (deleted in another tab?).", http.StatusNotFound)
	default:
		http.Error(w, capitalize(err.Error())+".", http.StatusBadRequest)
	}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// headerJSON is JSON for a header. Browsers read headers as Latin-1, so
// everything beyond ASCII is escaped: a "—" would arrive as three characters.
func headerJSON(v any) string {
	b, _ := json.Marshal(v)
	var out strings.Builder
	for _, r := range string(b) {
		switch {
		case r < 0x80:
			out.WriteRune(r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}

// trigger sets HX-Trigger with one event and its detail.
func trigger(w http.ResponseWriter, name string, detail any) {
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{name: detail}))
}

// navigate has the page load another selection (a full load: simplest, and
// the event stream reconnects with a replay).
func navigate(w http.ResponseWriter, to sel) {
	w.Header().Set("HX-Redirect", to.URL())
	w.WriteHeader(http.StatusNoContent)
}

// ---- images

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}(\.thumb)?$`)

// handleImageFile serves /img/<uuid> (the PNG) and /img/<uuid>.thumb (the
// JPEG thumbnail). Files are immutable: the uuid names one image forever.
func (s *Server) handleImageFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("uuid")
	if !uuidRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	id, thumb := strings.CutSuffix(name, ".thumb")
	img, err := s.st.ImageByUUID(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	file := filepath.Join(s.st.Dir, filepath.FromSlash(img.File))
	if thumb {
		file = store.ThumbFile(file)
	}
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, file)
}

func (s *Server) handleImageFavorite(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.st.SetFavorite(id, r.PostFormValue("on") == "1"); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	s.section("stage")(w, r)
}

// undoList keeps deleted images restorable for undoTTL; the parked files go
// when it expires.
type undoList struct {
	mu    sync.Mutex
	items map[string][]*store.DeletedImage
}

var undoTTL = 10 * time.Minute

func (u *undoList) add(st *store.Store, ds ...*store.DeletedImage) string {
	token := randomToken()
	u.mu.Lock()
	if u.items == nil {
		u.items = map[string][]*store.DeletedImage{}
	}
	u.items[token] = ds
	u.mu.Unlock()
	time.AfterFunc(undoTTL, func() {
		for _, d := range u.take(token) {
			st.ForgetDeleted(d)
		}
	})
	return token
}

func (u *undoList) take(token string) []*store.DeletedImage {
	u.mu.Lock()
	defer u.mu.Unlock()
	ds := u.items[token]
	delete(u.items, token)
	return ds
}

// file is the file of the n-th image of an Undo, while it can still be undone.
func (u *undoList) file(token string, n int) (string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	ds := u.items[token]
	if n < 0 || n >= len(ds) {
		return "", false
	}
	return ds[n].File, true
}

// maxUndoThumbs is how many thumbnails the notice of a delete shows; "+N" for the rest.
const maxUndoThumbs = 8

// handleUndoThumb serves a thumbnail of what a notice can bring back, from where it is parked.
func (s *Server) handleUndoThumb(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	n, err := strconv.Atoi(r.PathValue("n"))
	file, ok := s.undo.file(token, n)
	if !ok && err == nil && n == 0 {
		file, ok = s.arcUndo.file(token)
	}
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, s.st.ParkedThumb(file))
}

// count is how many deleted images wait for Undo.
func (u *undoList) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for _, ds := range u.items {
		n += len(ds)
	}
	return n
}

// forget drops every Undo at once, with the parked files (Purge history).
func (u *undoList) forget(st *store.Store) {
	u.mu.Lock()
	items := u.items
	u.items = nil
	u.mu.Unlock()
	for _, ds := range items {
		for _, d := range ds {
			st.ForgetDeleted(d)
		}
	}
}

// imageIDs reads the repeated id parameter (query or form).
func imageIDs(r *http.Request) []int64 {
	_ = r.ParseForm()
	var ids []int64
	seen := map[int64]bool{}
	for _, v := range r.Form["id"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// imageAfter is the image to show once ids are gone: the one before it in
// History, which is the next newer one, else the one after it, else 0.
func (s *Server) imageAfter(id int64, ids []int64) (int64, error) {
	if id == 0 || !slices.Contains(ids, id) {
		return id, nil
	}
	img, err := s.st.Image(id)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	versions, err := s.st.Versions(img.PromptID)
	if err != nil {
		return 0, err
	}
	images, err := s.st.Images(img.PromptID)
	if err != nil {
		return 0, err
	}
	var newer int64
	passed := false
	for _, v := range versions { // History's order: by version, then newest first
		for _, i := range images {
			switch {
			case i.VersionID != v.ID:
			case i.ID == id:
				if newer != 0 {
					return newer, nil
				}
				passed = true
			case slices.Contains(ids, i.ID):
			case passed:
				return i.ID, nil
			default:
				newer = i.ID
			}
		}
	}
	return 0, nil
}

// imagesDialog confirms deleting one or more images.
type imagesDialog struct {
	Images []deleteImage
	Placed int // how many are in collections
	Kept   int // start images among the picked ones
}

// deleteImage shows what it takes to make the image again: whoever has a
// screenshot of the dialog can.
type deleteImage struct {
	store.Image
	Ver   int    // number of its version
	Title string // of its prompt
}

// maxDelete caps one delete: a selection is clicked together by hand.
const maxDelete = 500

func (s *Server) handleImagesDeleteDialog(w http.ResponseWriter, r *http.Request) {
	ids := imageIDs(r)
	if len(ids) == 0 || len(ids) > maxDelete {
		http.Error(w, "Select the images to delete first.", http.StatusBadRequest)
		return
	}
	var d imagesDialog
	vers, titles := map[int64]int{}, map[int64]string{}
	for _, id := range ids {
		img, err := s.st.Image(id)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted meanwhile
		} else if err != nil {
			serverError(w, err)
			return
		}
		if img.Origin == "start" {
			d.Kept++
			continue
		}
		if _, ok := vers[img.VersionID]; !ok {
			ver, err := s.st.Version(img.VersionID)
			if err != nil {
				fail(w, err)
				return
			}
			p, err := s.st.Prompt(img.PromptID)
			if err != nil {
				fail(w, err)
				return
			}
			vers[img.VersionID], titles[img.PromptID] = ver.Number, p.Title
		}
		n, err := s.st.InCollections(store.ByImage, id)
		if err != nil {
			serverError(w, err)
			return
		}
		d.Placed += n
		d.Images = append(d.Images, deleteImage{Image: img, Ver: vers[img.VersionID], Title: titles[img.PromptID]})
	}
	if len(d.Images) == 0 {
		err := store.ErrNotFound
		if d.Kept > 0 {
			err = store.ErrStart
		}
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "imagesdialog", v)
}

// handleImagesDelete deletes the confirmed images. The answer is the toast
// with Undo (for all of them); the page refreshes from the images event,
// and if the shown image went, the URL moves on to the one after it.
func (s *Server) handleImagesDelete(w http.ResponseWriter, r *http.Request) {
	ids := imageIDs(r)
	if len(ids) == 0 || len(ids) > maxDelete {
		http.Error(w, "Select the images to delete first.", http.StatusBadRequest)
		return
	}
	cur := parseSel(r.URL.Query())
	next, err := s.imageAfter(cur.Image, ids)
	if err != nil {
		serverError(w, err)
		return
	}
	var ds []*store.DeletedImage
	var ferr error
	for _, id := range ids {
		d, err := s.st.DeleteImage(id)
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrStart) && len(ids) > 1 {
			continue
		} else if err != nil {
			ferr = err
			break
		}
		ds = append(ds, d)
	}
	if len(ds) > 0 {
		s.settle()
		s.hub.notify(event{Topic: evQueue}) // waiting redraws of them are gone
	}
	if ferr != nil && len(ds) == 0 {
		fail(w, ferr)
		return
	}
	for _, d := range ds {
		if d.Image.ID == cur.Image {
			w.Header().Set("HX-Push-Url", cur.WithImage(next).URL())
			// The images event may have refreshed the page before the URL
			// changed: once more after it did.
			w.Header().Set("HX-Trigger-After-Swap", "mig:moved")
		}
	}
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{"mig:dlgclose": "", "mig:seldone": ""}))
	v := s.baseView(r)
	if len(ds) > 0 {
		// Deletes in a row grow one notice: its Undo brings back them all, the newest first.
		if join := r.FormValue("join"); join != "" {
			ds = append(ds, s.undo.take(join)...)
		}
		v.Undo = s.undo.add(s.st, ds...)
	}
	v.Dialog = struct {
		Deleted int
		Thumbs  []int // indexes of the thumbnails shown
		More    int
		Err     error
	}{len(ds), make([]int, min(len(ds), maxUndoThumbs)), max(0, len(ds)-maxUndoThumbs), ferr}
	s.render(w, http.StatusOK, "deleted", v)
}

// handleUndoForget is × on the notice: the delete is final at once, the files too.
func (s *Server) handleUndoForget(w http.ResponseWriter, r *http.Request) {
	for _, d := range s.undo.take(r.PathValue("token")) {
		s.st.ForgetDeleted(d)
	}
	w.WriteHeader(http.StatusOK) // empties the toast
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

// ---- folders

type folderDialog struct {
	Folder   store.Folder // ID 0: a new one
	ParentID int64
	Parents  []folderRow
	Error    string
}

// handleFolderDialog renders the new-folder (?parent=) or edit-folder (?id=)
// dialog.
func (s *Server) handleFolderDialog(w http.ResponseWriter, r *http.Request) {
	v := s.baseView(r)
	d := folderDialog{}
	q := r.URL.Query()
	if id, _ := strconv.ParseInt(q.Get("id"), 10, 64); id > 0 {
		f, err := s.st.Folder(id)
		if err != nil {
			fail(w, err)
			return
		}
		d.Folder, d.ParentID = f, f.ParentID.Int64
	} else {
		d.ParentID, _ = strconv.ParseInt(q.Get("parent"), 10, 64)
		all, err := s.st.AllFolders()
		if err != nil {
			serverError(w, err)
			return
		}
		d.Parents = flattenFolders(all, nil, d.ParentID)
	}
	v.Dialog = d
	s.render(w, http.StatusOK, "folderdialog", v)
}

// handleFolderSave creates (no id) or updates a folder from the dialog. A
// rejected name re-renders the dialog with the message.
func (s *Server) handleFolderSave(w http.ResponseWriter, r *http.Request) {
	id := formID(r, "id")
	name := strings.TrimSpace(r.PostFormValue("name"))
	var err error
	var f store.Folder
	if id == 0 {
		f, err = s.st.CreateFolder(formID(r, "parent"), name)
	} else {
		err = s.st.UpdateFolder(id, name, r.PostFormValue("config"))
		f.ID = id
	}
	if err != nil {
		v := s.baseView(r)
		d := folderDialog{Folder: store.Folder{ID: id, Name: name}, ParentID: formID(r, "parent"), Error: capitalize(err.Error()) + "."}
		if id == 0 {
			all, _ := s.st.AllFolders()
			d.Parents = flattenFolders(all, nil, d.ParentID)
		} else if old, err := s.st.Folder(id); err == nil {
			d.Folder.ConfigName = old.ConfigName
		}
		v.Dialog = d
		s.render(w, http.StatusOK, "folderdialog", v)
		return
	}
	s.settle()
	if id == 0 {
		navigate(w, sel{Folder: f.ID})
		return
	}
	trigger(w, "mig:dlgclose", nil)
	w.Header().Set("HX-Reswap", "none")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleFolderMove(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	index, _ := strconv.Atoi(r.PostFormValue("index"))
	if err := s.st.MoveFolder(id, formID(r, "parent"), index); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

type deleteDialog struct {
	Kind, Name, Action string
	store.Contents
	Versions int
}

func (s *Server) handleFolderDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	path, err := s.st.FolderPath(id)
	if err != nil {
		fail(w, err)
		return
	}
	c, err := s.st.FolderContents(id)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = deleteDialog{Kind: "folder", Name: path, Action: "/folders/" + strconv.FormatInt(id, 10) + "/delete", Contents: c}
	s.render(w, http.StatusOK, "deletedialog", v)
}

func (s *Server) handleFolderDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	f, err := s.st.Folder(id)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.st.DeleteFolder(id); err != nil {
		fail(w, err)
		return
	}
	s.stopDeleted()
	s.settle()
	navigate(w, sel{Folder: f.ParentID.Int64})
}

// ---- prompts

func (s *Server) handlePromptNew(w http.ResponseWriter, r *http.Request) {
	var p store.Prompt
	var err error
	if r.PostFormValue("kind") == store.KindEdit {
		p, err = s.st.CreateEditPrompt(formID(r, "folder"))
	} else {
		p, err = s.st.CreateEmptyPrompt(formID(r, "folder"))
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
}

// promptConfig stores the config chosen in the generate bar, if it is not
// the prompt's already.
func (s *Server) promptConfig(p *store.Prompt, name string) error {
	if name == p.ConfigName.String {
		return nil
	}
	if _, known := s.cfg().Configs[name]; name != "" && !known {
		return fmt.Errorf("no image model named %s", name)
	}
	if err := s.st.SetPromptConfig(p.ID, name); err != nil {
		return err
	}
	p.ConfigName = sql.NullString{String: name, Valid: name != ""}
	return nil
}

// handlePromptConfig saves the config and answers with the config and size
// fields. The size stays as it is chosen.
func (s *Server) handlePromptConfig(w http.ResponseWriter, r *http.Request) {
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
	if err := s.promptConfig(&p, r.PostFormValue("config")); err != nil {
		fail(w, err)
		return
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
// the editor the undoable way (app.js, mig:settext).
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
	// The events fire in the order of their names: the dialog closes first, as
	// the editor is inert behind it.
	trigger(w, "mig:settext", map[string]string{"text": text})
	trigger2(w, "mig:dlgclose")
	s.section("edstatus")(w, r)
}

// changesDialog is the editor's text against the current version.
type changesDialog struct {
	PromptID int64
	Number   int
	HTML     template.HTML // "" = the same text
}

// handleChangesDialog compares the text as it is in the editor (the saved
// draft can be a moment behind). Whitespace always shows: it counts.
func (s *Server) handleChangesDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	cur, err := s.st.LatestVersion(id)
	if err != nil {
		fail(w, err)
		return
	}
	d := changesDialog{PromptID: id, Number: cur.Number}
	if text := formText(r); text != cur.Text {
		d.HTML = diffHTML(cur.Text, text, true)
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "changesdialog", v)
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

// moveDialog chooses another folder for a prompt.
type moveDialog struct {
	Kind, Name string
	Action     string
	Folders    []folderRow // Selected: where it is now
}

func (s *Server) handlePromptMoveDialog(w http.ResponseWriter, r *http.Request) {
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
	s.moveDialog(w, r, moveDialog{Kind: "prompt", Name: promptName(p), Action: "/prompts/" + strconv.FormatInt(id, 10) + "/move"}, p.FolderID)
}

func (s *Server) moveDialog(w http.ResponseWriter, r *http.Request, d moveDialog, folder int64) {
	all, err := s.st.AllFolders()
	if err != nil {
		serverError(w, err)
		return
	}
	d.Folders = flattenFolders(all, nil, folder)
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "movedialog", v)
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
	versions, images, err := s.st.PromptContents(id)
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
		Contents: store.Contents{Images: images, Placed: placed}, Versions: versions}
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
	if p.Edits() { // back to the image it was made from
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

// versionDialog confirms deleting one version of a prompt's text.
type versionDialog struct {
	ID             int64
	Number, Images int
	Placed         int // images in collections
	Jobs           int // waiting or running
	Current, Only  bool
	Draft          bool // the prompt has unsaved text
}

// handleVersionPromptDialog shows a version's text, to read or to copy into
// the clipboard (app.js, data-copytext).
func (s *Server) handleVersionPromptDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ver, err := s.st.Version(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = ver
	s.render(w, http.StatusOK, "promptdialog", v)
}

func (s *Server) handleVersionDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ver, err := s.st.Version(id)
	if err != nil {
		fail(w, err)
		return
	}
	versions, _, err := s.st.PromptContents(ver.PromptID)
	if err != nil {
		serverError(w, err)
		return
	}
	latest, err := s.st.LatestVersion(ver.PromptID)
	if err != nil {
		serverError(w, err)
		return
	}
	p, err := s.st.Prompt(ver.PromptID)
	if err != nil {
		fail(w, err)
		return
	}
	images, jobs, err := s.st.VersionContents(id)
	if err != nil {
		serverError(w, err)
		return
	}
	placed, err := s.st.InCollections(store.ByVersion, id)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = versionDialog{ID: id, Number: ver.Number, Images: images, Placed: placed, Jobs: jobs,
		Current: latest.ID == id, Only: versions < 2, Draft: p.DraftText.Valid}
	s.render(w, http.StatusOK, "versiondialog", v)
}

// handleVersionDelete deletes a version with its images and reloads the
// page on the prompt (the diff or image shown may have gone with it).
func (s *Server) handleVersionDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ver, err := s.st.DeleteVersion(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.stopDeleted()
	p, err := s.st.Prompt(ver.PromptID)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
}
