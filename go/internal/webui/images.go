package webui

import (
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/store"
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}(\.thumb)?$`)

// handleImageFile serves /img/<uuid> (the PNG, of a video its still) and /img/<uuid>.thumb (the
// JPEG thumbnail), of an image or a source. Files are immutable: the uuid names one image forever.
func (s *Server) handleImageFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("uuid")
	if !uuidRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	id, thumb := strings.CutSuffix(name, ".thumb")
	cache := "private, max-age=31536000, immutable"
	img, err := s.st.ImageByUUID(id)
	name = img.PNG()
	if errors.Is(err, store.ErrNotFound) {
		var x store.Source
		x, err = s.st.SourceByUUID(id)
		if name = x.PNG(); x.Video() {
			cache = "private, no-cache"                                                      // the user can choose another frame
			if n, _ := strconv.Atoi(r.URL.Query().Get("frame")); n > 0 && n != x.Use.Frame { // of an older revision
				if x.Use.Frame = n; s.st.HasFrame(x) {
					name, thumb = x.PNG(), false
				} else {
					name = store.StillFile(x.File)
				}
			} else if !s.st.HasFrame(x) || thumb {
				name = store.StillFile(x.File)
			}
		}
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	file := filepath.Join(s.st.Dir, filepath.FromSlash(name))
	if thumb {
		file = store.ThumbFile(file)
	}
	w.Header().Set("Cache-Control", cache)
	http.ServeFile(w, r, file)
}

// handlePlayFile serves /vid/<uuid> and /aud/<uuid>, the MP4 or FLAC of a prompt, its source media or an archive, any part of it, as players ask.
func (s *Server) handlePlayFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("uuid")
	img, err := s.st.ImageByUUID(id)
	file, plays := img.File, img.Plays()
	if errors.Is(err, store.ErrNotFound) {
		var f store.ArchiveFile
		f, err = s.st.ArchiveFileByUUID(id)
		file, plays = f.File, f.Plays()
	}
	if errors.Is(err, store.ErrNotFound) {
		var x store.Source
		x, err = s.st.SourceByUUID(id)
		file, plays = x.File, x.Plays()
	}
	if err != nil || !plays {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	kind := "video/mp4"
	if filepath.Ext(file) == ".flac" {
		kind = "audio/flac"
	}
	w.Header().Set("Content-Type", kind)
	http.ServeFile(w, r, filepath.Join(s.st.Dir, filepath.FromSlash(file)))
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

// imageIDs reads the repeated id parameter (query or form).
func imageIDs(r *http.Request) []int64 { return formIDs(r, "id") }

// formIDs are all ids of a field, each once.
func formIDs(r *http.Request, field string) []int64 {
	_ = r.ParseForm()
	var ids []int64
	seen := map[int64]bool{}
	for _, v := range r.Form[field] {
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
	revisions, err := s.st.Revisions(img.PromptID)
	if err != nil {
		return 0, err
	}
	images, err := s.st.Images(img.PromptID)
	if err != nil {
		return 0, err
	}
	var newer int64
	passed := false
	for _, v := range revisions { // History's order: by revision, then newest first
		for _, i := range images {
			switch {
			case i.RevisionID != v.ID:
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
}

// deleteImage shows what it takes to make the image again: whoever has a
// screenshot of the dialog can.
type deleteImage struct {
	store.Image
	Rev   int    // number of its revision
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
	revs, titles := map[int64]int{}, map[int64]string{}
	for _, id := range ids {
		img, err := s.st.Image(id)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted meanwhile
		} else if err != nil {
			serverError(w, err)
			return
		}
		if _, ok := revs[img.RevisionID]; !ok {
			rev, err := s.st.Revision(img.RevisionID)
			if err != nil {
				fail(w, err)
				return
			}
			p, err := s.st.Prompt(img.PromptID)
			if err != nil {
				fail(w, err)
				return
			}
			revs[img.RevisionID], titles[img.PromptID] = rev.Number, p.Title
		}
		n, err := s.st.InCollections(store.ByImage, id)
		if err != nil {
			serverError(w, err)
			return
		}
		d.Placed += n
		d.Images = append(d.Images, deleteImage{Image: img, Rev: revs[img.RevisionID], Title: titles[img.PromptID]})
	}
	if len(d.Images) == 0 {
		fail(w, store.ErrNotFound)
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
		if errors.Is(err, store.ErrNotFound) {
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
			// Replaced, not pushed: there is no way back to a deleted image.
			w.Header().Set("HX-Replace-Url", cur.WithImage(next).URL())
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
		v.Undo = s.undo.add(ds)
	}
	d := newUndoNotice(len(ds), ferr)
	if len(ds) > 0 && !slices.ContainsFunc(ds, func(d *store.DeletedImage) bool { return d.Media != ds[0].Media }) {
		d.What = store.MediaWord(ds[0].Media)
	}
	v.Dialog = d
	s.render(w, http.StatusOK, "deleted", v)
}
