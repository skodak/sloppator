package webui

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/skodak/sloppator/go/internal/store"
)

// pickedItems are the items picked on the page of the folder "from" that are still in it.
// Without any it has answered, and ok is false.
func (s *Server) pickedItems(w http.ResponseWriter, r *http.Request) (it store.Items, from int64, ok bool) {
	if ids := formIDs(r, "from"); len(ids) == 1 {
		from = ids[0]
	}
	if _, err := s.st.Folder(from); err != nil { // 0 would be all folders below
		fail(w, err)
		return it, from, false
	}
	items, err := s.folderItems(from)
	if err != nil {
		serverError(w, err)
		return it, from, false
	}
	prompts, colls, arcs := formIDs(r, "prompts"), formIDs(r, "collections"), formIDs(r, "archives")
	for _, x := range items {
		switch {
		case x.Prompt != nil && slices.Contains(prompts, x.Prompt.ID):
			it.Prompts = append(it.Prompts, x.Prompt.ID)
		case x.Collection != nil && slices.Contains(colls, x.Collection.ID):
			it.Collections = append(it.Collections, x.Collection.ID)
		case x.Archive != nil && slices.Contains(arcs, x.Archive.ID):
			it.Archives = append(it.Archives, x.Archive.ID)
		}
	}
	if it.Len() == 0 {
		http.Error(w, "Nothing picked is in this folder any more.", http.StatusBadRequest)
		return it, from, false
	}
	return it, from, true
}

// itemsURL is path with the items, as pickedItems reads them.
func itemsURL(path string, it store.Items, from int64) string {
	q := url.Values{"from": {strconv.FormatInt(from, 10)}}
	for name, ids := range map[string][]int64{"prompts": it.Prompts, "collections": it.Collections, "archives": it.Archives} {
		for _, id := range ids {
			q.Add(name, strconv.FormatInt(id, 10))
		}
	}
	return path + "?" + q.Encode()
}

func countItems(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}

func (s *Server) handleItemsMovePanel(w http.ResponseWriter, r *http.Request) {
	if it, from, ok := s.pickedItems(w, r); ok {
		s.movePanel(w, r, moveTo{Kind: countItems(it.Len()), Action: itemsURL("/items/move", it, from)}, from)
	}
}

// handleItemsMove leaves the page where it is, to go on sorting.
func (s *Server) handleItemsMove(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.pickedItems(w, r)
	if !ok {
		return
	}
	to, err := s.st.Folder(formID(r, "folder"))
	if err == nil {
		err = s.st.MoveItems(it, to.ID)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.itemsDone(w, "Moved "+countItems(it.Len())+" to "+to.Name+".")
}

func (s *Server) handleItemsDeleteDialog(w http.ResponseWriter, r *http.Request) {
	it, from, ok := s.pickedItems(w, r)
	if !ok {
		return
	}
	c, err := s.st.ItemsContents(it)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = deleteDialog{Kind: "items", Name: countItems(it.Len()), Action: itemsURL("/items/delete", it, from), Contents: c}
	s.render(w, http.StatusOK, "itemsdelete", v)
}

func (s *Server) handleItemsDelete(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.pickedItems(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteItems(it); err != nil {
		fail(w, err)
		return
	}
	s.stopDeleted()
	s.itemsDone(w, "Deleted "+countItems(it.Len())+".")
}

func (s *Server) itemsDone(w http.ResponseWriter, text string) {
	s.settle()
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{"mig:toast": map[string]string{"text": text}, "mig:dlgclose": ""}))
	w.WriteHeader(http.StatusNoContent)
}
