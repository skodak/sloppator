package webui

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/store"
)

// folderItem is one item of the prompts column: a prompt, a collection or an archive.
type folderItem struct {
	Prompt     *store.PromptSummary
	Collection *store.CollectionSummary
	Archive    *store.ArchiveSummary
}

// folderItems merges a folder's prompts, collections and archives, which share one order.
func (s *Server) folderItems(folder int64) ([]folderItem, error) {
	prompts, err := s.st.Prompts(folder)
	if err != nil {
		return nil, err
	}
	colls, err := s.st.Collections(folder)
	if err != nil {
		return nil, err
	}
	arcs, err := s.st.Archives(folder)
	if err != nil {
		return nil, err
	}
	var out []folderItem
	for i := range arcs {
		out = append(out, folderItem{Archive: &arcs[i]})
	}
	for i := range prompts {
		out = append(out, folderItem{Prompt: &prompts[i]})
	}
	for i := range colls {
		out = append(out, folderItem{Collection: &colls[i]})
	}
	at := func(it folderItem) int {
		switch {
		case it.Prompt != nil:
			return it.Prompt.Position
		case it.Archive != nil:
			return it.Archive.Position
		}
		return it.Collection.Position
	}
	slices.SortStableFunc(out, func(a, b folderItem) int { return cmp.Compare(at(a), at(b)) })
	return out, nil
}

func collectionName(c store.Collection) string {
	if c.Title != "" {
		return c.Title
	}
	return "(untitled)"
}

func (s *Server) handleCollectionNew(w http.ResponseWriter, r *http.Request) {
	c, err := s.st.CreateCollection(formID(r, "folder"), "")
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: c.FolderID, Collection: c.ID})
}

// collectionDone answers a change that the page shows through its events.
func (s *Server) collectionDone(w http.ResponseWriter, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCollectionRename(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.collectionDone(w, s.st.RenameCollection(id, r.PostFormValue("title")))
}

func (s *Server) handleCollectionMoveDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	c, err := s.st.Collection(id)
	if err != nil {
		fail(w, err)
		return
	}
	s.moveDialog(w, r, moveDialog{Kind: "collection", Name: collectionName(c), Action: fmt.Sprintf("/collections/%d/move", id)}, c.FolderID)
}

// handleCollectionMove is handlePromptMove for a collection.
func (s *Server) handleCollectionMove(w http.ResponseWriter, r *http.Request) {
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
	err := s.st.MoveCollection(id, folder, index)
	if err == nil && open {
		s.settle()
		navigate(w, sel{Folder: folder, Collection: id})
		return
	}
	s.collectionDone(w, err)
}

func (s *Server) handleCollectionDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	c, err := s.st.Collection(id)
	if err != nil {
		fail(w, err)
		return
	}
	pages, err := s.st.CollectionImages(id)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = struct {
		ID     int64
		Name   string
		Images int
	}{id, collectionName(c), len(pages)}
	s.render(w, http.StatusOK, "colldelete", v)
}

func (s *Server) handleCollectionDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	c, err := s.st.Collection(id)
	if err == nil {
		err = s.st.DeleteCollection(id)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: c.FolderID})
}

func (s *Server) handleCollectionImageMove(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	index, err := strconv.Atoi(r.PostFormValue("index"))
	if err != nil {
		http.Error(w, "Where to?", http.StatusBadRequest)
		return
	}
	s.collectionDone(w, s.st.MoveInCollection(id, formID(r, "image"), index))
}

func (s *Server) handleCollectionCover(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	s.collectionDone(w, s.st.SetCover(id, formID(r, "image"), r.PostFormValue("on") == "1"))
}

// handleCollectionImageRemove answers with the notice, whose Undo sends back
// where the image was.
func (s *Server) handleCollectionImageRemove(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	image := formID(r, "image")
	at, err := s.st.RemoveFromCollection(id, image)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	cover := "0"
	if at.Cover {
		cover = "1"
	}
	v := s.baseView(r)
	v.Dialog = struct {
		CollectionID int64
		Vals         map[string]string
	}{id, map[string]string{"image": strconv.FormatInt(image, 10), "position": strconv.Itoa(at.Position), "cover": cover}}
	s.render(w, http.StatusOK, "removed", v)
}

func (s *Server) handleCollectionImageRestore(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	position, err := strconv.Atoi(r.PostFormValue("position"))
	if err != nil {
		http.Error(w, "Where to?", http.StatusBadRequest)
		return
	}
	if err := s.st.PutBack(formID(r, "image"), store.Place{CollectionID: id, Position: position, Cover: r.PostFormValue("cover") == "1"}); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.WriteHeader(http.StatusOK) // empties the notice
}

// collectDialog adds images to a collection, an existing or a new one.
type collectDialog struct {
	Images     []store.Image
	Choices    []collectChoice // by folder, as in the tree
	Folder     int64           // of a new one
	FolderName string
}

type collectChoice struct {
	ID       int64
	Name     string // with the path of its folder
	Images   int
	Selected bool // the one changed last
}

func (s *Server) handleCollectDialog(w http.ResponseWriter, r *http.Request) {
	ids := imageIDs(r)
	if len(ids) == 0 || len(ids) > maxDelete {
		http.Error(w, "Select the images to add first.", http.StatusBadRequest)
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
	colls, err := s.st.Collections(0)
	if err != nil {
		serverError(w, err)
		return
	}
	last, newest := -1, ""
	for _, f := range flattenFolders(all, nil, 0) {
		path := ""
		for _, c := range colls {
			if c.FolderID != f.ID {
				continue
			}
			if path == "" {
				if path, err = s.st.FolderPath(f.ID); err != nil {
					serverError(w, err)
					return
				}
			}
			if c.Updated > newest {
				last, newest = len(d.Choices), c.Updated
			}
			d.Choices = append(d.Choices, collectChoice{ID: c.ID, Name: path + ": " + collectionName(c.Collection), Images: c.Images})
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
	s.render(w, http.StatusOK, "collectdialog", v)
}

func (s *Server) handleCollect(w http.ResponseWriter, r *http.Request) {
	ids, id := imageIDs(r), formID(r, "collection")
	if len(ids) == 0 {
		http.Error(w, "Select the images to add first.", http.StatusBadRequest)
		return
	}
	var c store.Collection
	var err error
	if id != 0 {
		c, err = s.st.Collection(id)
	} else {
		c, err = s.st.CreateCollection(formID(r, "folder"), r.PostFormValue("title"))
	}
	if err != nil {
		fail(w, err)
		return
	}
	n, err := s.st.AddToCollection(c.ID, ids)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	text := "Added to " + collectionName(c) + "."
	switch {
	case n == 0 && len(ids) == 1:
		text = "It is in " + collectionName(c) + " already."
	case n == 0:
		text = "They are in " + collectionName(c) + " already."
	case len(ids) > 1:
		text = fmt.Sprintf("Added %d to %s.", n, collectionName(c))
		if n < len(ids) {
			text += fmt.Sprintf(" %d there already.", len(ids)-n)
		}
	}
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{
		"mig:toast": map[string]string{"text": text}, "mig:dlgclose": "", "mig:seldone": ""}))
	w.WriteHeader(http.StatusNoContent)
}

// source is the prompt shown beside a collection, to drag its images over.
type source struct {
	Prompt store.Prompt
	Name   string
	Images []sourceImage // newest first, as in the history
}

type sourceImage struct {
	store.Image
	Rev int
	In  bool // in the collection already
}

// ToAdd counts the images not in the collection yet.
func (src *source) ToAdd() int {
	n := 0
	for _, img := range src.Images {
		if !img.In {
			n++
		}
	}
	return n
}

// loadSource fills v.Source from v.Sel.From; a prompt that is gone closes it.
func (s *Server) loadSource(v *view) error {
	p, err := s.st.Prompt(v.Sel.From)
	if errors.Is(err, store.ErrNotFound) {
		v.Sel.From = 0
		return nil
	} else if err != nil {
		return err
	}
	src := &source{Prompt: p}
	in := map[int64]bool{}
	for _, page := range v.Pages {
		in[page.ID] = true
	}
	revisions, err := s.st.Revisions(p.ID)
	if err != nil {
		return err
	}
	text := ""
	if len(revisions) > 0 {
		text = revisions[0].Text
	}
	src.Name = cmp.Or(p.Title, strings.TrimSpace(text), "#"+strconv.FormatInt(p.ID, 10))
	number := map[int64]int{}
	for _, rev := range revisions {
		number[rev.ID] = rev.Number
	}
	images, err := s.st.Images(p.ID)
	if err != nil {
		return err
	}
	for _, img := range images {
		src.Images = append(src.Images, sourceImage{img, number[img.RevisionID], in[img.ID]})
	}
	v.Source = src
	return nil
}

// sourceNode is a folder in the tree to choose a prompt from. Folders and
// prompts without images are left out.
type sourceNode struct {
	Name    string
	Open    bool
	Prompts []sourceChoice
	Kids    []sourceNode
}

type sourceChoice struct {
	store.PromptSummary
	In       int // how many of its images are in the collection
	URL      string
	Selected bool
}

// openAll is up to how many prompts the whole tree starts open.
const openAll = 30

func (s *Server) handleSourceDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	c, err := s.st.Collection(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	tree, err := s.sourceTree(c, v.Sel.From)
	if err != nil {
		serverError(w, err)
		return
	}
	v.Dialog = tree
	s.render(w, http.StatusOK, "sourcedialog", v)
}

func (s *Server) sourceTree(c store.Collection, from int64) ([]sourceNode, error) {
	// Start at the prompt shown, else where the last image came from.
	folder := c.FolderID
	pages, err := s.st.CollectionImages(c.ID)
	if err != nil {
		return nil, err
	}
	in := map[int64]int{} // by prompt
	for _, p := range pages {
		in[p.PromptID]++
	}
	if n := len(pages); from == 0 && n > 0 {
		from = pages[n-1].PromptID
	}
	if p, err := s.st.Prompt(from); err == nil {
		folder = p.FolderID
	}
	all, err := s.st.AllFolders()
	if err != nil {
		return nil, err
	}
	prompts := map[int64][]sourceChoice{}
	total := 0
	for _, f := range all {
		ps, err := s.st.Prompts(f.ID)
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			if p.Images > 0 {
				prompts[f.ID] = append(prompts[f.ID], sourceChoice{p, in[p.ID], sel{Folder: c.FolderID, Collection: c.ID, From: p.ID}.URL(), p.ID == from})
				total++
			}
		}
	}
	var walk func(parent int64) []sourceNode
	walk = func(parent int64) (out []sourceNode) {
		for _, f := range all {
			if f.ParentID.Int64 != parent {
				continue
			}
			n := sourceNode{Name: f.Name, Prompts: prompts[f.ID], Kids: walk(f.ID)}
			n.Open = total <= openAll || f.ID == folder || slices.ContainsFunc(n.Kids, func(k sourceNode) bool { return k.Open })
			if len(n.Prompts) > 0 || len(n.Kids) > 0 {
				out = append(out, n)
			}
		}
		return out
	}
	return walk(0), nil
}

// handleCollectionAddAll appends the images of a prompt that are not in the
// collection yet, oldest first, as a collection reads forward.
func (s *Server) handleCollectionAddAll(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	c, err := s.st.Collection(id)
	if err != nil {
		fail(w, err)
		return
	}
	images, err := s.st.Images(formID(r, "from"))
	if err != nil {
		fail(w, err)
		return
	}
	ids := make([]int64, 0, len(images))
	for i := len(images) - 1; i >= 0; i-- {
		ids = append(ids, images[i].ID)
	}
	n, err := s.st.AddToCollection(c.ID, ids)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	text := fmt.Sprintf("Added %d to %s.", n, collectionName(c))
	if n == 1 {
		text = "Added 1 image to " + collectionName(c) + "."
	} else if n == 0 {
		text = "They are in " + collectionName(c) + " already."
	}
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{"mig:toast": map[string]string{"text": text}}))
	w.WriteHeader(http.StatusNoContent)
}

// handleCollectionImagePut takes an image dragged over from a prompt.
func (s *Server) handleCollectionImagePut(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	index, err := strconv.Atoi(r.PostFormValue("index"))
	if err != nil {
		http.Error(w, "Where to?", http.StatusBadRequest)
		return
	}
	s.collectionDone(w, s.st.PutInCollection(id, formID(r, "image"), index))
}
