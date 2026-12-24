package webui

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// folderPanel is the settings of a folder, in the side panel.
type folderPanel struct {
	ID           int64
	Title        string // its name as saved
	Name, Preset string // the fields
	Inherited    string // the model preset without one of its own
	From         string // the folder that has it, "" for the default one
	Error        string
}

func (s *Server) handleFolderPanel(w http.ResponseWriter, r *http.Request) {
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
	s.folderSettings(w, r, folderPanel{ID: id, Name: f.Name, Preset: f.PresetName.String})
}

func (s *Server) folderSettings(w http.ResponseWriter, r *http.Request, d folderPanel) {
	all, err := s.st.AllFolders()
	if err != nil {
		serverError(w, err)
		return
	}
	byID := map[int64]store.Folder{}
	for _, f := range all {
		byID[f.ID] = f
	}
	f, ok := byID[d.ID]
	if !ok {
		fail(w, store.ErrNotFound)
		return
	}
	d.Title = f.Name
	for f, ok = byID[f.ParentID.Int64]; ok && d.Inherited == ""; f, ok = byID[f.ParentID.Int64] {
		d.Inherited, d.From = f.PresetName.String, f.Name
	}
	if d.Inherited == "" {
		d.Inherited, d.From = s.cfg().DefaultName(config.Image), ""
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "folderpanel", v)
}

// handleFolderSave creates (no id) or updates a folder. A rejected name shows a
// message in its form.
func (s *Server) handleFolderSave(w http.ResponseWriter, r *http.Request) {
	id, name := formID(r, "id"), strings.TrimSpace(r.PostFormValue("name"))
	if id == 0 {
		f, err := s.st.CreateFolder(formID(r, "parent"), name)
		if err != nil {
			v := s.baseView(r)
			v.Dialog = capitalize(err.Error()) + "."
			s.render(w, http.StatusOK, "newfoldererr", v)
			return
		}
		s.settle()
		// The page of all folders stays, and shows it.
		trigger(w, "mig:newfolder", map[string]string{"id": strconv.FormatInt(f.ID, 10), "parent": strconv.FormatInt(f.ParentID.Int64, 10)})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	preset := r.PostFormValue("preset")
	if err := s.st.UpdateFolder(id, name, preset); err != nil {
		s.folderSettings(w, r, folderPanel{ID: id, Name: name, Preset: preset, Error: capitalize(err.Error()) + "."})
		return
	}
	s.settle()
	trigger(w, "mig:dlgclose", nil)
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
	Revisions int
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
	// The page of all folders stays where it is.
	if cur, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil && parseSel(cur.Query()).Tree {
		trigger(w, "mig:dlgclose", nil)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	navigate(w, sel{Folder: f.ParentID.Int64})
}
