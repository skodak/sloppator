package webui

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"

	"github.com/skodak/sloppator/go/internal/store"
)

// folderItem is one item of the prompts column: a prompt or a collection.
type folderItem struct {
	Prompt     *store.PromptSummary
	Collection *store.CollectionSummary
}

// folderItems merges a folder's prompts and collections, which share one order.
func (s *Server) folderItems(folder int64) ([]folderItem, error) {
	prompts, err := s.st.Prompts(folder)
	if err != nil {
		return nil, err
	}
	colls, err := s.st.Collections(folder)
	if err != nil {
		return nil, err
	}
	var out []folderItem
	for i := range prompts {
		out = append(out, folderItem{Prompt: &prompts[i]})
	}
	for i := range colls {
		out = append(out, folderItem{Collection: &colls[i]})
	}
	at := func(it folderItem) int {
		if it.Prompt != nil {
			return it.Prompt.Position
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

// addDialog picks images for a collection from the prompts of a folder. The
// picks are kept by the page (app.js), so they may come from several folders.
type addDialog struct {
	ID      int64
	Name    string
	Folders []addFolder
	Prompts []addPrompt
}

type addFolder struct {
	folderRow
	Images int
}

type addPrompt struct {
	Prompt store.PromptSummary
	Images []addImage
}

type addImage struct {
	store.Image
	In bool // in the collection already
}

// handleCollectionAddDialog renders the dialog or, with ?folder=, only the
// images of another folder.
func (s *Server) handleCollectionAddDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	c, err := s.st.Collection(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	d := addDialog{ID: id, Name: collectionName(c)}
	err = func() error {
		pages, err := s.st.CollectionImages(id)
		if err != nil {
			return err
		}
		in := map[int64]bool{}
		for _, p := range pages {
			in[p.ID] = true
		}
		counts, err := s.st.ImagesByFolder()
		if err != nil {
			return err
		}
		all, err := s.st.AllFolders()
		if err != nil {
			return err
		}
		// Start where the last image came from, else beside the collection,
		// else anywhere there is something.
		folder, asked := v.Sel.Folder, v.Sel.Folder != 0
		if !asked {
			folder = c.FolderID
			if len(pages) > 0 {
				folder = pages[len(pages)-1].FolderID
			}
		}
		rows := flattenFolders(all, nil, 0)
		if !asked && counts[folder] == 0 {
			if i := slices.IndexFunc(rows, func(f folderRow) bool { return counts[f.ID] > 0 }); i >= 0 {
				folder = rows[i].ID
			}
		}
		for _, f := range rows {
			f.Selected = f.ID == folder
			d.Folders = append(d.Folders, addFolder{f, counts[f.ID]})
		}
		prompts, err := s.st.Prompts(folder)
		if err != nil {
			return err
		}
		for _, p := range prompts {
			images, err := s.st.Images(p.ID)
			if err != nil {
				return err
			}
			if len(images) == 0 {
				continue
			}
			ap := addPrompt{Prompt: p}
			for _, img := range images {
				ap.Images = append(ap.Images, addImage{img, in[img.ID]})
			}
			d.Prompts = append(d.Prompts, ap)
		}
		return nil
	}()
	if err != nil {
		serverError(w, err)
		return
	}
	v.Dialog = d
	name := "collectionadd"
	if v.Sel.Folder != 0 {
		name = "addlist"
	}
	s.render(w, http.StatusOK, name, v)
}
