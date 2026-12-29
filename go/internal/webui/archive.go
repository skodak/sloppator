package webui

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/pic"
	"github.com/skodak/sloppator/go/internal/store"
)

// An archive owns its pictures: uploads and copies of images, kept when their
// prompts are deleted. Its page looks like a prompt with its history: the stage, and the items at the right,
// in the user's order.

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

func (s *Server) handleArchiveMovePanel(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	a, err := s.st.Archive(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.movePanel(w, r, moveTo{Kind: "archive", Name: archiveName(a), Action: fmt.Sprintf("/archives/%d/move", id)}, a.FolderID)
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

// handleArchiveUpload takes one file; upload.js sends several one after another.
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

// archiveFiles are the items of the request: the one of the path, or file.
func (s *Server) archiveFiles(r *http.Request) (fs []store.ArchiveFile, err error) {
	ids := formIDs(r, "file")
	if id, ok := pathID(r); ok {
		ids = []int64{id}
	}
	for _, id := range ids {
		f, err := s.st.ArchiveFile(id)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted meanwhile
		} else if err != nil {
			return nil, err
		}
		fs = append(fs, f)
	}
	if len(fs) == 0 {
		return nil, store.ErrNotFound
	}
	return fs, nil
}

// itemsWord is what some items are.
func itemsWord(fs []store.ArchiveFile) string {
	word := ""
	for _, f := range fs {
		if word != "" && word != f.Media {
			return "item"
		}
		word = f.Media
	}
	if word == store.MediaImage {
		return "picture"
	}
	return store.MediaWord(word)
}

// handleArchiveFileDeleteDialog asks first: the archive is the copy kept against accidents.
func (s *Server) handleArchiveFileDeleteDialog(w http.ResponseWriter, r *http.Request) {
	fs, err := s.archiveFiles(r)
	if err != nil {
		fail(w, err)
		return
	}
	a, err := s.st.Archive(fs[0].ArchiveID)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = struct {
		Files    []store.ArchiveFile
		What, In string
	}{fs, itemsWord(fs), archiveName(a)}
	s.render(w, http.StatusOK, "arcfiledelete", v)
}

func (s *Server) handleArchiveFileFavorite(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	s.collectionDone(w, s.st.SetArchiveFavorite(id, r.PostFormValue("on") == "1"))
}

func (s *Server) handleArchiveFileRename(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	s.collectionDone(w, s.st.RenameArchiveFile(id, r.PostFormValue("name")))
}

// handleArchiveFileDelete deletes and answers with the notice and its Undo. A delete
// while the notice of an earlier one shows joins it (join), as images do.
func (s *Server) handleArchiveFileDelete(w http.ResponseWriter, r *http.Request) {
	fs, err := s.archiveFiles(r)
	if err != nil {
		fail(w, err)
		return
	}
	gone := func(f store.ArchiveFile) bool {
		return slices.ContainsFunc(fs, func(x store.ArchiveFile) bool { return x.ID == f.ID })
	}
	cur, next := parseSel(r.URL.Query()), int64(0)
	moved := gone(store.ArchiveFile{ID: cur.Item})
	if moved { // the one after it is shown then, or the last one
		all, err := s.st.ArchiveFiles(cur.Archive)
		if err != nil {
			serverError(w, err)
			return
		}
		past := false
		for _, f := range all {
			past = past || f.ID == cur.Item
			if !gone(f) {
				if next = f.ID; past {
					break
				}
			}
		}
	}
	var done []store.ArchiveFile
	for _, f := range fs {
		if f, err = s.st.DeleteArchiveFile(f.ID); err != nil {
			break
		}
		done = append(done, f)
	}
	if len(done) == 0 {
		fail(w, err)
		return
	}
	if moved { // as handleImagesDelete
		w.Header().Set("HX-Replace-Url", cur.WithItem(next).URL())
		w.Header().Set("HX-Trigger-After-Swap", "mig:moved")
	}
	s.settle()
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{"mig:dlgclose": "", "mig:seldone": ""}))
	done = append(s.arcUndo.take(r.FormValue("join")), done...)
	v := s.baseView(r)
	v.Undo = s.arcUndo.add(done)
	d := newUndoNotice(len(done), err)
	d.What = itemsWord(done)
	v.Dialog = d
	s.render(w, http.StatusOK, "arcdeleted", v)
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

// handleArchiveFile serves /arc/<uuid> (the PNG, of a video its still) and /arc/<uuid>.thumb, as handleImageFile.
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
	file := filepath.Join(s.st.Dir, filepath.FromSlash(f.PNG()))
	if thumb {
		file = store.ThumbFile(file)
	} else {
		_ = s.st.MarkArchiveViewed(f.ID)
	}
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, file)
}

// handleArchiveCopy copies the images (id) or items of an archive (file), in their order, or one of the source media (src), as new files of the archive.
func (s *Server) handleArchiveCopy(w http.ResponseWriter, r *http.Request) {
	ids, files, id := imageIDs(r), formIDs(r, "file"), formID(r, "archive")
	src := formID(r, "src")
	if len(ids)+len(files) == 0 && src == 0 {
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
	if src != 0 {
		if _, err := s.st.CopySourceToArchive(a.ID, src); err != nil {
			fail(w, err)
			return
		}
		n++
	}
	for _, imgID := range ids {
		img, err := s.st.Image(imgID)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted meanwhile
		}
		if err == nil {
			_, err = s.st.CopyToArchive(a.ID, img)
		}
		if err != nil {
			s.settle()
			fail(w, err)
			return
		}
		n++
	}
	for _, fileID := range files {
		_, err := s.st.CopyArchiveFile(a.ID, fileID)
		if errors.Is(err, store.ErrNotFound) {
			continue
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

// handleArchiveFileEditPanel asks for the folder of a new edit of an archive item, or a video of it.
func (s *Server) handleArchiveFileEditPanel(w http.ResponseWriter, r *http.Request) {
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
	s.movePanel(w, r, moveTo{Edit: "/arc/" + f.UUID + ".thumb", Video: toVideo(r), Field: "file", ID: id, Action: r.URL.Path}, a.FolderID)
}

// handleArchiveFileEdit makes a new edit of an archive item, last in the folder chosen, or a video prompt that begins with it.
func (s *Server) handleArchiveFileEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	f, err := s.st.ArchiveFile(id)
	if err == nil && f.Plays() {
		err = errNotPicture
	}
	if err != nil {
		fail(w, err)
		return
	}
	p, err := s.newFrom(r)
	if err != nil {
		fail(w, err)
		return
	}
	if _, err = s.st.SourceFromItem(p.Part, id, 0); err != nil {
		_ = s.st.DeletePrompt(p.ID) // just made, for nothing
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
}

// handleArchiveFileInfo tells about an item what the details of an image tell about that.
func (s *Server) handleArchiveFileInfo(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	f, err := s.st.ArchiveFile(id)
	if err != nil {
		fail(w, err)
		return
	}
	d, err := s.itemInfo(f)
	if err != nil {
		serverError(w, err)
		return
	}
	// The one on the stage, to mark what is different.
	if with, _ := strconv.ParseInt(r.FormValue("with"), 10, 64); with > 0 && with != id {
		if other, err := s.st.ArchiveFile(with); err == nil && other.ArchiveID == f.ArchiveID {
			compareInfo(&d, &infoDialog{Rows: itemRows(other)})
		}
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "iteminfo", v)
}

// itemRows is what the item itself tells.
func itemRows(f store.ArchiveFile) []infoRow {
	rows := []infoRow{{Label: "Size", Value: f.Size()}}
	if f.Audio() {
		rows = nil
	}
	if f.Plays() {
		rows = append(rows, infoRow{Label: "Length", Value: fmt.Sprintf("%.1f s", f.Length.Seconds())})
	}
	added := f.CreatedAt
	if t, err := time.Parse(time.RFC3339Nano, f.CreatedAt); err == nil {
		added = t.Local().Format("2 Jan 2006 15:04")
	}
	return append(rows, infoRow{Label: "Added", Value: added}, infoRow{Label: "File", Value: f.File})
}

// itemInfo begins with what it was made from: its parts, or the image it is a copy of.
func (s *Server) itemInfo(f store.ArchiveFile) (infoDialog, error) {
	d := infoDialog{}
	if err := s.stitchRows(&d.Rows, f.Stitch(), "Part "); err != nil {
		return d, err
	}
	if l := f.Lineage; l.Transition != "" {
		d.Rows = append(d.Rows, infoRow{Label: "Transition", Value: fmt.Sprintf("%s, %d frames", l.Transition, l.TransitionFrames)})
	}
	if o := f.Origin(); o != nil {
		rows, err := s.lineageRows("Copy of", o)
		if err != nil {
			return d, err
		}
		d.Rows = append(d.Rows, rows...)
	}
	d.Rows = append(append(d.Rows, infoRow{Label: "Name", Value: orNone(f.Name)}), itemRows(f)...)
	// And what was made of it.
	films, err := s.st.StitchedFrom(f.ID)
	if err != nil {
		return d, err
	}
	for _, film := range films {
		row, err := s.itemRow("Stitched into", film)
		if err != nil {
			return d, err
		}
		d.Rows = append(d.Rows, row)
	}
	ps, err := s.st.PromptsBeginningWithItem(f.ID)
	if err != nil {
		return d, err
	}
	d.Rows = append(d.Rows, promptRows("Source of", ps)...)
	return d, nil
}

// lineageRows tells what a copy was made from, and that in turn, back to the beginning.
func (s *Server) lineageRows(label string, o *store.Origin) (rows []infoRow, err error) {
	var with []*store.Origin // of what is made from several, after the first of them
	for (o != nil || len(with) > 0) && len(rows) < maxParts {
		for i, x := range append([]*store.Origin{o}, with...) {
			switch {
			case x == nil: // a video with only an end
				continue
			case x.End && o == nil:
				label = "Ends with"
			case x.End:
				label = "and ends with"
			case i > 0:
				label = "and from"
			}
			row, err := s.originRow(label, *x)
			if err != nil {
				return nil, err
			}
			rows = append(rows, row)
		}
		if o == nil {
			break
		}
		label, with, o = fromLabel(*o), o.With, o.From
	}
	return rows, nil
}

// fromLabel says what o.From is to o.
func fromLabel(o store.Origin) string {
	switch {
	case o.Made == gen.Edit:
		return "Edited from"
	case o.Made == gen.Regenerate:
		return "Regenerated from"
	case o.Made == "start" && o.At > 0:
		return fmt.Sprintf("Frame %d of", o.At)
	case o.Made == "start" && o.From != nil && o.From.Media == store.MediaVideo:
		return "Last frame of"
	case o.Made == "start":
		return "Copy of"
	case o.Media == store.MediaVideo && o.From != nil && (o.From.As != "" || slices.ContainsFunc(o.With, func(x *store.Origin) bool { return !x.End })):
		return "Follows"
	case o.Media == store.MediaVideo:
		return "Begins with"
	}
	return "Redrawn from"
}

// originRow tells what a copy was made from, as the database has it now, as the lineage itself has only ids: the original while it is there, else its prompt, where the seed can be typed
// to make it again.
func (s *Server) originRow(label string, o store.Origin) (infoRow, error) {
	what := fmt.Sprintf("%s #%d", store.MediaWord(o.Media), o.Drip)
	rest := fmt.Sprintf(", seed %d", o.Seed)
	if o.Made == "start" {
		what, rest = store.MediaWord(o.Media), "" // its number says nothing to anybody
	}
	p, err := s.st.Prompt(o.Prompt)
	if errors.Is(err, store.ErrNotFound) {
		return infoRow{Label: label, Value: fmt.Sprintf("%s (deleted with its prompt #%d)%s, file %s", what, o.Prompt, rest, o.UUID)}, nil
	} else if err != nil {
		return infoRow{}, err
	}
	in := fmt.Sprintf("rev%d of %s", o.Rev, promptName(p))
	if v, err := s.st.Revision(o.Revision); err == nil { // its part can have another number by now
		in = v.Label() + " of " + promptName(p)
	} else if p.Parts > 1 {
		in = fmt.Sprintf("rev%d of a deleted part of %s", o.Rev, promptName(p))
		if q, err := s.st.PromptOfPart(cmp.Or(o.Part, store.PartID(p.ID))); err == nil && q.ID == p.ID {
			in = store.RevLabel(q.InPart(), o.Rev) + " of " + promptName(p)
		}
	}
	if o.Made == "start" {
		in = "in the source media of " + promptName(p)
		x, err := s.st.Source(o.Drip)
		if errors.Is(err, store.ErrNotFound) {
			return infoRow{Label: label, Value: what + " (deleted), " + in + ", file " + o.UUID,
				Image: &infoImage{URL: sel{Folder: p.FolderID, Prompt: p.ID}.URL(), Name: in, Before: what + " (deleted), ", Rest: ", file " + o.UUID}}, nil
		} else if err != nil {
			return infoRow{}, err
		}
		return infoRow{Label: label, Value: what + ", " + in, Image: &infoImage{Key: "s" + strconv.FormatInt(x.ID, 10),
			URL: sel{Folder: p.FolderID, Prompt: p.ID}.WithSource(x.ID).URL(), Thumb: x.ThumbURL(), Name: what + ", " + in}}, nil
	}
	img, err := s.st.Image(o.Drip)
	if errors.Is(err, store.ErrNotFound) {
		to := sel{Folder: p.FolderID, Prompt: p.ID}
		if _, err := s.st.Revision(o.Revision); err == nil && o.Rev > 0 {
			to = to.WithDiff(o.Revision)
		}
		return infoRow{Label: label, Value: what + " (deleted), " + in + rest + ", file " + o.UUID,
			Image: &infoImage{URL: to.URL(), Name: in, Before: what + " (deleted), ", Rest: rest + ", file " + o.UUID}}, nil
	} else if err != nil {
		return infoRow{}, err
	}
	rest += ", " + img.PresetName
	return infoRow{Label: label, Value: what + ", " + in + rest, Image: &infoImage{Key: strconv.FormatInt(o.Drip, 10),
		URL: sel{Folder: p.FolderID, Prompt: p.ID, Image: o.Drip}.URL(), Thumb: "/img/" + img.UUID + ".thumb", Name: what + ", " + in, Rest: rest}}, nil
}

// itemRow names an archive item, to open it.
func (s *Server) itemRow(label string, f store.ArchiveFile) (infoRow, error) {
	a, err := s.st.Archive(f.ArchiveID)
	if err != nil {
		return infoRow{}, err
	}
	i := &infoImage{Key: "a" + strconv.FormatInt(f.ID, 10), URL: sel{Folder: a.FolderID, Archive: a.ID, Item: f.ID}.URL(),
		Thumb: "/arc/" + f.UUID + ".thumb", Name: cmp.Or(f.Name, "(no name)"), Rest: ", in the archive " + archiveName(a)}
	return infoRow{Label: label, Value: i.Name + i.Rest, Image: i}, nil
}

func promptRows(label string, ps []store.Prompt) (rows []infoRow) {
	for _, p := range ps {
		rows = append(rows, infoRow{Label: label, Value: promptName(p), Image: &infoImage{URL: sel{Folder: p.FolderID, Prompt: p.ID}.URL(), Name: promptName(p)}})
	}
	return rows
}

// copyRows tell where an image or video went.
func (s *Server) copyRows(img store.Image) (rows []infoRow, err error) {
	files, err := s.st.CopiesOf(img.ID)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		row, err := s.itemRow("Copied to", f)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	ps, err := s.st.PromptsBeginningWith(img.ID)
	if err != nil {
		return nil, err
	}
	label := "Source of"
	if img.Video() {
		label = "Continued in"
	}
	return append(rows, promptRows(label, ps)...), nil
}

// maxParts is where the list of parts stops: a film stitched to itself again and again has no end of them.
const maxParts = 60

// stitchRows adds the parts of a stitched video, each followed by what it is a copy of, or by its own parts: "Part 1",
// "Part 1.1". A part that is gone since is told as it was noted then.
func (s *Server) stitchRows(rows *[]infoRow, parts []store.StitchPart, label string) error {
	for i, p := range parts {
		if len(*rows) >= maxParts {
			return nil
		}
		name := label + strconv.Itoa(i+1)
		row := infoRow{Label: name}
		frames := fmt.Sprintf(", frames %d to %d", p.From, p.To)
		f, err := s.st.ArchiveFile(p.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			row.Value = fmt.Sprintf("item #%d (deleted)%s, file %s", p.ID, frames, p.UUID)
		case err != nil:
			return err
		default:
			if row, err = s.itemRow(name, f); err != nil {
				return err
			}
			row.Image.Rest = frames
			row.Value = row.Image.Name + frames
			p.Origin, p.Parts = f.Origin(), f.Stitch()
		}
		*rows = append(*rows, row)
		if p.Origin != nil {
			from, err := s.lineageRows("Copy of", p.Origin)
			if err != nil {
				return err
			}
			*rows = append(*rows, from...)
		}
		if err := s.stitchRows(rows, p.Parts, name+"."); err != nil {
			return err
		}
	}
	return nil
}
