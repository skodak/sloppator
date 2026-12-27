package webui

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/skodak/sloppator/go/internal/store"
)

// The side panel (panels.js) that asks where to: images to a collection or an archive,
// an item to another folder. Each choice is a row, a click on it does it.

// addTo adds images to a collection or an archive, an existing or a new one.
type addTo struct {
	Kind    string // collection or archive
	Images  []store.Image
	Files   bool        // they are items of an archive
	Src     bool        // it is one of the source media
	Last    []addChoice // changed last, when there are many
	All     []addGroup  // then all of them, as in the tree
	Folder  int64       // of a new one: that of the first image, until another is chosen
	In      string      // its name
	Folders []folderRow // to choose from
	Flagged bool        // all flagged images: the panel follows them
}

// Archive tells the words apart: archives get copies.
func (d addTo) Archive() bool { return d.Kind == "archive" }

// Word is what they are: "image", "video" or "sound", or "item" for a mix of them.
func (d addTo) Word() string {
	word := ""
	for _, img := range d.Images {
		if word != "" && word != img.Media {
			return "item"
		}
		word = img.Media
	}
	return store.MediaWord(cmp.Or(word, store.MediaImage))
}

type addChoice struct {
	ID, Folder int64
	Kind       string
	Path, Name string // Path only outside the group of its folder
	Count      int
	Updated    string
	First      bool // gets the focus
}

type addGroup struct {
	Path string
	To   []addChoice
}

// lastChoices is how many of those changed last stand above all of them.
const lastChoices = 4

func (s *Server) handleCollectPanel(w http.ResponseWriter, r *http.Request) {
	colls, err := s.st.Collections(0)
	if err != nil {
		serverError(w, err)
		return
	}
	var to []addChoice
	for _, c := range colls {
		to = append(to, addChoice{ID: c.ID, Folder: c.FolderID, Name: collectionName(c.Collection), Count: c.Images, Updated: c.Updated})
	}
	s.addPanel(w, r, "collection", to)
}

func (s *Server) handleArchiveCopyPanel(w http.ResponseWriter, r *http.Request) {
	arcs, err := s.st.Archives(0)
	if err != nil {
		serverError(w, err)
		return
	}
	var to []addChoice
	for _, a := range arcs {
		if len(formIDs(r, "file")) > 0 && a.ID == parseSel(r.URL.Query()).Archive {
			continue // they are there
		}
		to = append(to, addChoice{ID: a.ID, Folder: a.FolderID, Name: archiveName(a.Archive), Count: a.Files, Updated: a.Updated})
	}
	s.addPanel(w, r, "archive", to)
}

var errOnlyVideos = errors.New("collections are for images only")

// onlyImages leaves the others out, as collections do not take them.
func (s *Server) onlyImages(ids []int64) (out []int64, err error) {
	for _, id := range ids {
		img, err := s.st.Image(id)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if !img.Plays() {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil, errOnlyVideos
	}
	return out, nil
}

// addPanel shows the images of the request (id, all flagged ones, or file: items of an archive) and where they can go.
func (s *Server) addPanel(w http.ResponseWriter, r *http.Request, kind string, to []addChoice) {
	d := addTo{Kind: kind, Flagged: r.FormValue("flagged") == "1"}
	if d.Flagged {
		var err error
		if d.Images, err = s.st.Flagged(); err != nil {
			serverError(w, err)
			return
		}
	} else if files := formIDs(r, "file"); len(files) > 0 && d.Archive() {
		d.Files = true
		for _, id := range files {
			f, err := s.st.ArchiveFile(id)
			if errors.Is(err, store.ErrNotFound) {
				continue
			} else if err != nil {
				serverError(w, err)
				return
			}
			a, err := s.st.Archive(f.ArchiveID)
			if err != nil {
				fail(w, err)
				return
			}
			d.Folder = a.FolderID
			d.Images = append(d.Images, store.Image{ID: f.ID, UUID: f.UUID, Media: f.Media}) // all that the panel shows
		}
		if len(d.Images) == 0 {
			fail(w, store.ErrNotFound)
			return
		}
	} else if ids := formIDs(r, "src"); len(ids) > 0 && d.Archive() {
		x, err := s.st.Source(ids[0])
		if err != nil {
			fail(w, err)
			return
		}
		d.Src = true
		d.Images = []store.Image{{ID: x.ID, UUID: x.UUID, PromptID: x.PromptID, Media: x.Media}}
	} else {
		ids := imageIDs(r)
		if len(ids) == 0 || len(ids) > maxDelete {
			http.Error(w, "Select the images first.", http.StatusBadRequest)
			return
		}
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
	}
	had := len(d.Images)
	if !d.Archive() {
		d.Images = slices.DeleteFunc(d.Images, store.Image.Plays)
	}
	if had > 0 && len(d.Images) == 0 {
		fail(w, errOnlyVideos)
		return
	}
	if len(d.Images) > 0 && !d.Files {
		p, err := s.st.Prompt(d.Images[0].PromptID)
		if err != nil {
			fail(w, err)
			return
		}
		d.Folder = p.FolderID
	}
	folders, err := s.st.AllFolders()
	if err != nil {
		serverError(w, err)
		return
	}
	if id, _ := strconv.ParseInt(r.FormValue("folder"), 10, 64); slices.ContainsFunc(folders, func(f store.Folder) bool { return f.ID == id }) {
		d.Folder = id // chosen before the panel was refreshed
	}
	d.Folders = flattenFolders(folders, nil, d.Folder)
	for _, f := range d.Folders {
		if f.ID == d.Folder {
			d.In = f.Name
		}
		var g addGroup
		for _, c := range to {
			if c.Folder != f.ID {
				continue
			}
			if g.Path == "" {
				if g.Path, err = s.st.FolderPath(f.ID); err != nil {
					serverError(w, err)
					return
				}
			}
			c.Kind = kind
			g.To = append(g.To, c)
			c.Path = g.Path
			d.Last = append(d.Last, c)
		}
		if len(g.To) > 0 {
			d.All = append(d.All, g)
		}
	}
	slices.SortStableFunc(d.Last, func(a, b addChoice) int { return cmp.Compare(b.Updated, a.Updated) })
	if len(d.Last) > lastChoices {
		d.Last = d.Last[:lastChoices]
	} else {
		d.All = nil // they are all there already
	}
	if len(d.Last) > 0 {
		d.Last[0].First = true
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "addto", v)
}

// moveTo puts a prompt, collection or archive last into another folder, or a new edit
// of an image into any.
type moveTo struct {
	Edit       string         // URL of the image to edit; else it is a move
	Video      bool           // not to edit, but to begin a video with
	Picture    bool           // nor that: Images are what an image is made from
	Prompts    []videoPrompt  // then also to add to one of these
	Images     []startPicture // of a video or image, more than one: Prompts are in the same form then
	Field      string         // that takes ID in POST /prompts/{id}/start
	ID         int64
	Kind, Name string
	Action     string
	Folders    []folderRow // Selected: where it is now
}

// videoPrompt is one of the video prompts seen last.
type videoPrompt struct {
	store.PromptSummary
	Path string
}

func (s *Server) movePanel(w http.ResponseWriter, r *http.Request, d moveTo, folder int64) {
	if d.Video || d.Picture {
		media := store.MediaVideo
		if d.Picture {
			media = store.MediaImage
		}
		ps, err := s.st.LastPrompts(media, lastChoices)
		if err != nil {
			serverError(w, err)
			return
		}
		for _, p := range ps {
			path, err := s.st.FolderPath(p.FolderID)
			if err != nil {
				serverError(w, err)
				return
			}
			d.Prompts = append(d.Prompts, videoPrompt{p, path})
		}
	}
	all, err := s.st.AllFolders()
	if err != nil {
		serverError(w, err)
		return
	}
	d.Folders = flattenFolders(all, nil, folder)
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "moveto", v)
}
