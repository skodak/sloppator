package webui

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/store"
)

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
	navigate(w, sel{Folder: f.ParentID.Int64})
}
