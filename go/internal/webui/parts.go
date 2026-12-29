package webui

// The parts of a prompt: a clip of a film, a page of a manga. One is active: the editor shows it, and all that is done with the text and
// the marks of the source media is done in it. Which one is in the URL, so that two tabs can work in two of them.

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/skodak/sloppator/go/internal/store"
)

// partItem is a part in the history. A prompt with only one shows none.
type partItem struct {
	store.Part
	Active      bool
	First, Last bool
	Sel         sel // to make it the active one
	// Revisions of the active one are those of the view; others have them only while all are shown in full.
	Revisions []revisionItem
	Star      []store.Image // its starred image, all that others show
	Images    int
	Waiting   int // images to come
	Fresh     int
	Oldest    sel // the oldest of Fresh
}

// selected is the prompt of the selection with its active part: that of the revision whose page is open, the one named, that of the
// image, or the one worked on last. The selection then names it, if there are more.
func (s *Server) selected(x *sel) (store.Prompt, error) {
	p, err := s.st.Prompt(x.Prompt)
	if err != nil {
		return p, err
	}
	if p.Parts < 2 {
		x.Part, x.Parts = 0, partsOpen
		return p, nil
	}
	part := x.Part
	if v, err := s.st.Revision(x.Diff); err == nil && v.PromptID == p.ID {
		part = v.PartID
	}
	if part == 0 && x.Image != 0 {
		if img, err := s.st.Image(x.Image); err == nil && img.PromptID == p.ID {
			if v, err := s.st.Revision(img.RevisionID); err == nil {
				part = v.PartID
			}
		}
	}
	if part != 0 && part != p.Part {
		if q, err := s.st.PromptOfPart(part); err == nil && q.ID == p.ID {
			p = q
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return p, err
		}
	}
	x.Part = p.Part
	return p, nil
}

// activeFor is the prompt of an image with the part that the page works in, or with that of the image.
func (s *Server) activeFor(r *http.Request, img store.Image) (store.Prompt, error) {
	return s.selected(&sel{Prompt: img.PromptID, Part: parseSel(r.URL.Query()).Part, Image: img.ID})
}

// partRevisions are those of the part of an image, newest first.
func (s *Server) partRevisions(img store.Image) ([]store.Revision, error) {
	v, err := s.st.Revision(img.RevisionID)
	if err != nil {
		return nil, err
	}
	return s.st.Revisions(v.PartID)
}

// selOf selects a prompt with its active part.
func selOf(p store.Prompt) sel {
	x := sel{Folder: p.FolderID, Prompt: p.ID}
	if p.Parts > 1 {
		x.Part = p.Part
	}
	return x
}

// How the history shows the parts. The first two are one mode for people: a click on a folded part opens it.
const (
	partsOpen  = ""      // the active one in full, of the others a row
	partsFold  = "fold"  // rows only
	partsStars = "stars" // the starred image of each and nothing else: the finished thing
	partsAll   = "all"   // all in full
)

func partsMode(s string) string {
	if s == partsFold || s == partsStars || s == partsAll {
		return s
	}
	return partsOpen
}

// WithPart makes another part the active one, in the same mode.
func (s sel) WithPart(id store.PartID) sel {
	s.Part, s.Image, s.Source = id, 0, 0
	if s.Parts == partsFold {
		s.Parts = partsOpen
	}
	return s.WithDiff(0)
}

// WithParts shows the parts in another way.
func (s sel) WithParts(mode string) sel { s.Parts = mode; return s }

// newest is the image to show when none is chosen: the newest of the active part, or its star where only these are shown, else the newest of the prompt. ims are those of the prompt, newest first.
func (s *Server) newest(p store.Prompt, ims []store.Image, stars bool) *store.Image {
	if len(ims) == 0 {
		return nil
	}
	if p.Parts > 1 {
		if revs, err := s.st.Revisions(p.Part); err == nil {
			in := func(img store.Image) bool {
				return slices.ContainsFunc(revs, func(v store.Revision) bool { return v.ID == img.RevisionID })
			}
			i := -1
			if stars {
				i = slices.IndexFunc(ims, func(img store.Image) bool { return img.Favorite && in(img) })
			}
			if i < 0 {
				i = slices.IndexFunc(ims, in)
			}
			if i >= 0 {
				return &ims[i]
			}
		}
	}
	return &ims[0]
}

// revisionItems gives the revisions of a part, newest first, their images.
func revisionItems(revisions []store.Revision, byRevision map[int64][]store.Image) (out []revisionItem) {
	for i, rev := range revisions {
		it := revisionItem{Revision: rev, Current: i == 0, Images: byRevision[rev.ID]}
		if i+1 < len(revisions) {
			prev, text := revisions[i+1].Text, rev.Text
			it.WhitespaceOnly = prev != text && sameWords(prev, text)
			it.OtherSources = rev.Known && revisions[i+1].Known && !rev.Uses.Same(revisions[i+1].Uses)
		}
		out = append(out, it)
	}
	return out
}

// partItems lists the parts for the history, when there are more than one.
func (s *Server) partItems(v *view, byRevision map[int64][]store.Image) error {
	if v.Prompt.Parts < 2 {
		return nil
	}
	parts, err := s.st.Parts(v.Prompt.ID)
	if err != nil {
		return err
	}
	for i, p := range parts {
		it := partItem{Part: p, Active: p.ID == v.Prompt.Part, First: i == 0, Last: i == len(parts)-1, Sel: v.Sel.WithPart(p.ID)}
		revisions := v.Revisions
		if !it.Active {
			l, err := s.st.Revisions(p.ID)
			if err != nil {
				return err
			}
			revisions = revisionItems(l, byRevision)
		}
		for _, rev := range revisions {
			for _, img := range rev.Images {
				it.Images++
				if img.Favorite {
					it.Star = append(it.Star, img)
				}
				if !img.Seen {
					if it.Fresh++; it.Oldest.Image == 0 || img.ID < it.Oldest.Image {
						it.Oldest = it.Sel.WithImage(img.ID)
					}
				}
			}
		}
		if it.Active || v.Sel.Parts == partsAll {
			it.Revisions = revisions
		}
		v.Parts = append(v.Parts, it)
	}
	return nil
}

// Label is what the editor and Generate call the active part, "" when it is the only one.
func (v view) PartLabel() string {
	if v.Prompt == nil || v.Prompt.InPart() == 0 {
		return ""
	}
	return "part " + strconv.Itoa(v.Prompt.InPart())
}

// handlePartAdd adds a part with the text and the marks of this one, after it or as the last, and opens it.
func (s *Server) handlePartAdd(w http.ResponseWriter, r *http.Request) {
	id, _ := pathPart(r)
	part, err := s.st.AddPart(id, r.PostFormValue("last") == "1")
	if err != nil {
		fail(w, err)
		return
	}
	s.openPart(w, r, part)
}

// openPart answers with the page with this part active.
func (s *Server) openPart(w http.ResponseWriter, r *http.Request, id store.PartID) {
	p, err := s.st.PromptOfPart(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	to := selOf(p)
	if p.Parts > 1 {
		to = to.WithParts(parseSel(r.URL.Query()).Parts).WithPart(id)
	}
	navigate(w, to)
}

func (s *Server) handlePartRenameDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathPart(r)
	p, err := s.st.PromptOfPart(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = partDialog{ID: id, Number: p.PartNumber, Name: p.PartName}
	s.render(w, http.StatusOK, "partname", v)
}

func (s *Server) handlePartRename(w http.ResponseWriter, r *http.Request) {
	id, _ := pathPart(r)
	if err := s.st.RenamePart(id, r.PostFormValue("name")); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	trigger(w, "mig:dlgclose", nil)
	w.WriteHeader(http.StatusNoContent)
}

// handlePartMove moves a part one place up or down ("by") and opens it, or, dragged, to a place ("index"), where the page stays as it is.
// The others are numbered anew.
func (s *Server) handlePartMove(w http.ResponseWriter, r *http.Request) {
	id, _ := pathPart(r)
	p, err := s.st.PromptOfPart(id)
	dragged := r.PostFormValue("index") != ""
	index, nerr := strconv.Atoi(cmp.Or(r.PostFormValue("index"), r.PostFormValue("by")))
	if err == nil && nerr != nil {
		err = errors.New("where to?")
	}
	if !dragged {
		index += p.PartNumber - 1
	}
	if err == nil {
		err = s.st.MovePart(id, index)
	}
	if err != nil {
		fail(w, err)
		return
	}
	if dragged {
		s.settle()
		s.hub.notify(event{Topic: evImages}) // their revisions have other numbers
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.openPart(w, r, id)
}

func (s *Server) handlePartDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathPart(r)
	p, err := s.st.PromptOfPart(id)
	if err != nil {
		fail(w, err)
		return
	}
	d := partDialog{ID: id, Number: p.PartNumber, Name: p.PartName, Media: p.Media}
	if d.Revisions, d.Images, d.Jobs, err = s.st.PartContents(id); err == nil {
		d.Placed, err = s.st.InCollections(store.ByPart, int64(id))
	}
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "partdialog", v)
}

// partDialog confirms deleting a part, or asks for its name.
type partDialog struct {
	ID                      store.PartID
	Number                  int
	Name, Media             string
	Revisions, Images, Jobs int
	Placed                  int // images in collections
}

// handlePartDelete deletes a part and opens the one that takes its place.
func (s *Server) handlePartDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := pathPart(r)
	p, err := s.st.PromptOfPart(id)
	if err == nil {
		err = s.st.DeletePart(id)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.stopDeleted()
	parts, err := s.st.Parts(p.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	s.openPart(w, r, parts[min(p.PartNumber, len(parts))-1].ID)
}
