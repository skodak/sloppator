package webui

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/skodak/sloppator/go/internal/pic"
	"github.com/skodak/sloppator/go/internal/store"
)

// An archive owns its pictures: uploads and copies of images, kept when their
// prompts are deleted. Its page takes the place of the prompt and the history.

func archiveName(a store.Archive) string {
	if a.Title != "" {
		return a.Title
	}
	return "(untitled)"
}

func (s *Server) handleArchiveNew(w http.ResponseWriter, r *http.Request) {
	a, err := s.st.CreateArchive(formID(r, "folder"), "")
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: a.FolderID, Archive: a.ID})
}

func (s *Server) handleArchiveRename(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.collectionDone(w, s.st.RenameArchive(id, r.PostFormValue("title")))
}

func (s *Server) handleArchiveMoveDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	a, err := s.st.Archive(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.moveDialog(w, r, moveDialog{Kind: "archive", Name: archiveName(a), Action: fmt.Sprintf("/archives/%d/move", id)}, a.FolderID)
}

// handleArchiveMove is handleCollectionMove for an archive.
func (s *Server) handleArchiveMove(w http.ResponseWriter, r *http.Request) {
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
	err := s.st.MoveArchive(id, folder, index)
	if err == nil && open {
		s.settle()
		navigate(w, sel{Folder: folder, Archive: id})
		return
	}
	s.collectionDone(w, err)
}

func (s *Server) handleArchiveDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	a, err := s.st.Archive(id)
	if err != nil {
		fail(w, err)
		return
	}
	files, err := s.st.ArchiveFiles(id)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = struct {
		ID    int64
		Name  string
		Files int
	}{id, archiveName(a), len(files)}
	s.render(w, http.StatusOK, "archivedelete", v)
}

func (s *Server) handleArchiveDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	a, err := s.st.Archive(id)
	if err == nil {
		err = s.st.DeleteArchive(id)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: a.FolderID})
}

// handleArchiveUpload takes one file; app.js sends several one after another.
// Photos are turned upright, into sRGB and stripped of metadata, as edits are.
func (s *Server) handleArchiveUpload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	data, name, err := uploaded(w, r)
	if err == nil && data == nil {
		err = errors.New("choose an image")
	}
	if err == nil {
		data, err = pic.PNG(data, maxStart)
	}
	if err == nil {
		_, err = s.st.AddArchiveFile(id, data, name, 0)
	}
	s.collectionDone(w, err)
}

func (s *Server) handleArchiveFileMove(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	index, err := strconv.Atoi(r.PostFormValue("index"))
	if err != nil {
		http.Error(w, "Where to?", http.StatusBadRequest)
		return
	}
	s.collectionDone(w, s.st.MoveArchiveFile(id, index))
}

// archiveUndo keeps deleted archive files restorable for undoTTL. One token holds
// the deletes joined in one notice, in the order they were made.
type archiveUndo struct {
	mu    sync.Mutex
	items map[string][]store.ArchiveFile
}

func (u *archiveUndo) add(st *store.Store, fs []store.ArchiveFile) string {
	token := randomToken()
	u.mu.Lock()
	if u.items == nil {
		u.items = map[string][]store.ArchiveFile{}
	}
	u.items[token] = fs
	u.mu.Unlock()
	time.AfterFunc(undoTTL, func() {
		for _, f := range u.take(token) {
			st.ForgetArchiveFile(f)
		}
	})
	return token
}

func (u *archiveUndo) take(token string) []store.ArchiveFile {
	u.mu.Lock()
	defer u.mu.Unlock()
	fs := u.items[token]
	delete(u.items, token)
	return fs
}

// handleArchiveFileDeleteDialog asks first: the archive is the copy kept against accidents.
func (s *Server) handleArchiveFileDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	f, err := s.st.ArchiveFile(id)
	if err != nil {
		fail(w, err)
		return
	}
	a, err := s.st.Archive(f.ArchiveID)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = struct {
		store.ArchiveFile
		In string
	}{f, archiveName(a)}
	s.render(w, http.StatusOK, "arcfiledelete", v)
}

// handleArchiveFileRenameDialog asks for a new name of an item.
func (s *Server) handleArchiveFileRenameDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	f, err := s.st.ArchiveFile(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = struct {
		store.ArchiveFile
		Error string
	}{ArchiveFile: f}
	s.render(w, http.StatusOK, "arcfilerename", v)
}

// handleArchiveFileRename renames an item; a bad name is told in the dialog.
func (s *Server) handleArchiveFileRename(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	err := s.st.RenameArchiveFile(id, r.PostFormValue("name"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, err)
		return
	} else if err != nil {
		f, ferr := s.st.ArchiveFile(id)
		if ferr != nil {
			fail(w, ferr)
			return
		}
		f.Name = r.PostFormValue("name")
		v := s.baseView(r)
		v.Dialog = struct {
			store.ArchiveFile
			Error string
		}{f, capitalize(err.Error()) + "."}
		s.render(w, http.StatusOK, "arcfilerename", v)
		return
	}
	s.settle()
	trigger2(w, "mig:dlgclose")
	w.WriteHeader(http.StatusNoContent) // nothing swapped: the dialog closes
}

// handleArchiveFileDelete deletes and answers with the notice and its Undo. A delete
// while the notice of an earlier one shows joins it (join), as images do.
func (s *Server) handleArchiveFileDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	f, err := s.st.DeleteArchiveFile(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	trigger2(w, "mig:dlgclose")
	fs := append(s.arcUndo.take(r.FormValue("join")), f)
	v := s.baseView(r)
	v.Undo = s.arcUndo.add(s.st, fs)
	thumbs := min(len(fs), maxUndoThumbs)
	v.Dialog = struct {
		Deleted int
		Thumbs  []int
		More    int
	}{len(fs), make([]int, thumbs), len(fs) - thumbs}
	s.render(w, http.StatusOK, "arcdeleted", v)
}

// handleArchiveUndoForget is × on the notice: the deletes are final at once, the files too.
func (s *Server) handleArchiveUndoForget(w http.ResponseWriter, r *http.Request) {
	for _, f := range s.arcUndo.take(r.PathValue("token")) {
		s.st.ForgetArchiveFile(f)
	}
	w.WriteHeader(http.StatusOK) // empties the toast
}

// handleArchiveUndo brings back the deletes of a notice, the last first, so
// that each goes back to its place.
func (s *Server) handleArchiveUndo(w http.ResponseWriter, r *http.Request) {
	fs := s.arcUndo.take(r.PathValue("token"))
	if len(fs) == 0 {
		http.Error(w, "Too late to undo.", http.StatusGone)
		return
	}
	var errs []error
	for i := len(fs) - 1; i >= 0; i-- {
		if err := s.st.UndoArchiveFile(fs[i]); err != nil {
			errs = append(errs, err)
		}
	}
	s.settle()
	if err := errors.Join(errs...); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusOK) // empties the toast
}

// handleArchiveFile serves /arc/<uuid> and /arc/<uuid>.thumb, as handleImageFile.
// The picture itself is looked at: it goes to the front of Last viewed.
func (s *Server) handleArchiveFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("uuid")
	if !uuidRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	id, thumb := strings.CutSuffix(name, ".thumb")
	f, err := s.st.ArchiveFileByUUID(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	file := filepath.Join(s.st.Dir, filepath.FromSlash(f.File))
	if thumb {
		file = store.ThumbFile(file)
	} else {
		_ = s.st.MarkArchiveViewed(f.ID)
	}
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, file)
}

// handleArchiveCopyDialog asks where to copy the images shown or picked; it is the
// dialog of collections, with archives.
func (s *Server) handleArchiveCopyDialog(w http.ResponseWriter, r *http.Request) {
	ids := imageIDs(r)
	if len(ids) == 0 || len(ids) > maxDelete {
		http.Error(w, "Select the images to copy first.", http.StatusBadRequest)
		return
	}
	var d collectDialog
	for _, id := range ids {
		img, err := s.st.Image(id)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted meanwhile
		} else if err != nil {
			serverError(w, err)
			return
		}
		d.Images = append(d.Images, img)
	}
	if len(d.Images) == 0 {
		fail(w, store.ErrNotFound)
		return
	}
	p, err := s.st.Prompt(d.Images[0].PromptID)
	if err != nil {
		fail(w, err)
		return
	}
	d.Folder = p.FolderID
	all, err := s.st.AllFolders()
	if err != nil {
		serverError(w, err)
		return
	}
	arcs, err := s.st.Archives(0)
	if err != nil {
		serverError(w, err)
		return
	}
	last, newest := -1, ""
	for _, f := range flattenFolders(all, nil, 0) {
		path := ""
		for _, a := range arcs {
			if a.FolderID != f.ID {
				continue
			}
			if path == "" {
				if path, err = s.st.FolderPath(f.ID); err != nil {
					serverError(w, err)
					return
				}
			}
			if a.Updated > newest {
				last, newest = len(d.Choices), a.Updated
			}
			d.Choices = append(d.Choices, collectChoice{ID: a.ID, Name: path + ": " + archiveName(a.Archive), Images: a.Files})
		}
		if f.ID == d.Folder {
			d.FolderName = f.Name
		}
	}
	if last >= 0 {
		d.Choices[last].Selected = true
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "arccopydialog", v)
}

// handleArchiveCopy copies the images, in their order, as new files of the archive.
func (s *Server) handleArchiveCopy(w http.ResponseWriter, r *http.Request) {
	ids, id := imageIDs(r), formID(r, "archive")
	if len(ids) == 0 {
		http.Error(w, "Select the images to copy first.", http.StatusBadRequest)
		return
	}
	var a store.Archive
	var err error
	if id != 0 {
		a, err = s.st.Archive(id)
	} else {
		a, err = s.st.CreateArchive(formID(r, "folder"), r.PostFormValue("title"))
	}
	if err != nil {
		fail(w, err)
		return
	}
	n := 0
	for _, imgID := range ids {
		img, err := s.st.Image(imgID)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted meanwhile
		}
		var data []byte
		if err == nil {
			data, err = os.ReadFile(filepath.Join(s.st.Dir, filepath.FromSlash(img.File)))
		}
		if err == nil {
			var name string
			if name, err = s.st.ImageLabel(img.ID); err == nil {
				_, err = s.st.AddArchiveFile(a.ID, data, name, img.ID)
			}
		}
		if err != nil {
			s.settle()
			fail(w, err)
			return
		}
		n++
	}
	s.settle()
	text := "Copied to " + archiveName(a) + "."
	if n > 1 {
		text = fmt.Sprintf("Copied %d to %s.", n, archiveName(a))
	}
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{
		"mig:toast": map[string]string{"text": text}, "mig:dlgclose": "", "mig:seldone": ""}))
	w.WriteHeader(http.StatusNoContent)
}

// startFromArchive copies an archive file into an edit prompt as its start.
func (s *Server) startFromArchive(promptID, fileID int64) error {
	f, err := s.st.ArchiveFile(fileID)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(s.st.Dir, filepath.FromSlash(f.File)))
	if err != nil {
		return err
	}
	_, err = s.st.SetStart(promptID, data, 0, cmp.Or(f.Name, "copy from an archive"))
	return err
}

// handleArchiveFileEdit makes a new edit of an archive item, last in the archive's folder.
func (s *Server) handleArchiveFileEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	f, err := s.st.ArchiveFile(id)
	if err != nil {
		fail(w, err)
		return
	}
	a, err := s.st.Archive(f.ArchiveID)
	if err != nil {
		fail(w, err)
		return
	}
	p, err := s.st.CreateEditPrompt(a.FolderID)
	if err != nil {
		fail(w, err)
		return
	}
	if err = s.startFromArchive(p.ID, id); err != nil {
		_ = s.st.DeletePrompt(p.ID) // just made, for nothing
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
}

// file is the file of the nth delete of an Undo, while it can still be undone.
func (u *archiveUndo) file(token string, n int) (string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fs := u.items[token]
	if n < 0 || n >= len(fs) {
		return "", false
	}
	return fs[n].File, true
}

// count is how many deleted archive files wait for Undo.
func (u *archiveUndo) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for _, fs := range u.items {
		n += len(fs)
	}
	return n
}

// forget drops every Undo at once, with the parked files (Purge history).
func (u *archiveUndo) forget(st *store.Store) {
	u.mu.Lock()
	items := u.items
	u.items = nil
	u.mu.Unlock()
	for _, fs := range items {
		for _, f := range fs {
			st.ForgetArchiveFile(f)
		}
	}
}
