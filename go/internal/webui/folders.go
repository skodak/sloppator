package webui

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/store"
)

// folderPanel is the settings of a folder, in the side panel.
type folderPanel struct {
	ID      int64
	Title   string            // its name as saved
	Name    string            // the field
	Presets map[string]string // chosen, by media
	Kinds   []folderKind      // to choose from
	Error   string
}

// folderKind is the choice of a model preset for one kind of result.
type folderKind struct {
	Media, Name string
	Preset      string // the one chosen, "" = inherited
	Inherited   string // the one it has without
	From        string // the folder that has it, "" for the default one
	Presets     []string
}

func foldersByID(all []store.Folder) map[int64]store.Folder {
	m := map[int64]store.Folder{}
	for _, f := range all {
		m[f.ID] = f
	}
	return m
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
	s.folderSettings(w, r, folderPanel{ID: id, Name: f.Name, Presets: f.Presets})
}

func (s *Server) folderSettings(w http.ResponseWriter, r *http.Request, d folderPanel) {
	all, err := s.st.AllFolders()
	if err != nil {
		serverError(w, err)
		return
	}
	byID := foldersByID(all)
	f, ok := byID[d.ID]
	if !ok {
		fail(w, store.ErrNotFound)
		return
	}
	d.Title = f.Name
	for _, k := range presetKinds {
		kind := folderKind{Media: k.media, Name: k.short, Preset: d.Presets[k.media], Presets: s.cfg().PresetsFor(k.media)}
		if len(kind.Presets) < 2 && kind.Preset == "" { // nothing to choose
			continue
		}
		kind.Inherited, kind.From = s.folderPreset(byID, f.ParentID.Int64, k.media)
		d.Kinds = append(d.Kinds, kind)
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "folderpanel", v)
}

// Sets are the model presets a folder sets itself, in the order of Settings.
func (f folderRow) Sets() (out []folderKind) {
	for _, k := range presetKinds {
		if name := f.Presets[k.media]; name != "" {
			out = append(out, folderKind{Media: k.media, Name: k.short, Preset: name})
		}
	}
	return out
}

// folderPreset is the model preset for a media in a folder: that of the nearest one that sets it, going up, which is from,
// else the default one.
func (s *Server) folderPreset(byID map[int64]store.Folder, id int64, media string) (name, from string) {
	for f, ok := byID[id]; ok; f, ok = byID[f.ParentID.Int64] {
		if name := f.Presets[media]; name != "" {
			return name, f.Name
		}
	}
	return s.cfg().DefaultName(media), ""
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
	presets := map[string]string{}
	for _, k := range presetKinds { // one that was not offered stays as it is
		if v, ok := r.PostForm["preset_"+k.media]; ok {
			presets[k.media] = v[0]
		}
	}
	if err := s.st.UpdateFolder(id, name, presets); err != nil {
		s.folderSettings(w, r, folderPanel{ID: id, Name: name, Presets: presets, Error: capitalize(err.Error()) + "."})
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
