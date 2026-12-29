package webui

import (
	"html"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/store"
)

// Search: the field at the top of the folder column, and its results as a page beside
// the folders, in place of all to their right (?search=…). The field asks for the whole
// page as it is typed into (search.js keeps it, as it is hx-preserve'd).

// searchLimit is how many hits each group shows at most.
const searchLimit = 100

type searchView struct {
	Groups []searchGroup
	// Missing is a uuid that names nothing (the search was for an image file).
	Missing string
}

// searchGroup is one kind of results.
type searchGroup struct {
	Name  string // "Prompts", …
	Items []searchItem
}

// searchItem is one result with where it leads.
type searchItem struct {
	store.SearchHit
	URL    string
	Thumb  string // URL of its picture, "" = none
	Others []searchRev
}

// searchRev is one more matching revision of a prompt, with where it leads.
type searchRev struct {
	store.SearchRevision
	URL string
}

// revisionURL opens a prompt at the newest image of a revision, or at its text.
func revisionURL(folder, prompt, revision, image int64) string {
	to := sel{Folder: folder, Prompt: prompt}
	if image != 0 {
		to.Image = image
	} else if revision != 0 {
		to.Diff, to.View = revision, viewRead
	}
	return to.URL()
}

func (s *Server) searchView(v *view) error {
	v.Found = &searchView{}
	q := v.Sel.Search
	if strings.TrimSpace(q) == "" {
		return nil
	}
	if found, ok, err := s.st.FindUUID(q); err != nil {
		return err
	} else if ok && found.Image == nil && found.Archive == nil {
		v.Found.Missing = found.UUID
		return nil
	}
	res, err := s.st.Search(q, searchLimit)
	if err != nil {
		return err
	}
	thumb := func(prefix, uuid string) string {
		if uuid == "" {
			return ""
		}
		return prefix + uuid + ".thumb"
	}
	var prompts, folders, colls, arcs []searchItem
	for _, h := range res.Prompts {
		it := searchItem{SearchHit: h, URL: revisionURL(h.FolderID, h.ID, h.RevisionID, h.ImageID), Thumb: thumb("/img/", h.Thumb)}
		if h.RevisionID == 0 && h.PartID != 0 { // found by the name of the part
			it.URL = sel{Folder: h.FolderID, Prompt: h.ID, Part: h.PartID}.URL()
		}
		for _, o := range h.Others {
			it.Others = append(it.Others, searchRev{o, revisionURL(h.FolderID, h.ID, o.RevisionID, o.ImageID)})
		}
		prompts = append(prompts, it)
	}
	for _, h := range res.Folders {
		folders = append(folders, searchItem{SearchHit: h, URL: sel{Folder: h.ID}.URL()})
	}
	for _, h := range res.Collections {
		colls = append(colls, searchItem{SearchHit: h, URL: sel{Folder: h.FolderID, Collection: h.ID}.URL(), Thumb: thumb("/img/", h.Thumb)})
	}
	for _, h := range res.Archives {
		arcs = append(arcs, searchItem{SearchHit: h, URL: sel{Folder: h.FolderID, Archive: h.ID}.URL(), Thumb: thumb("/arc/", h.Thumb)})
	}
	var items []searchItem
	for _, h := range res.ArchiveFiles {
		u := sel{Folder: h.FolderID, Archive: h.ArchiveID, Item: h.ID}.URL()
		items = append(items, searchItem{SearchHit: h, URL: u, Thumb: thumb("/arc/", h.Thumb)})
	}
	var chats []searchItem
	for _, h := range res.Chats {
		u := sel{Chats: true, Chat: h.ID}.URL()
		if h.MessageID != 0 {
			u += "#m" + strconv.FormatInt(h.MessageID, 10)
		}
		h.Path = "Chats"
		chats = append(chats, searchItem{SearchHit: h, URL: u})
	}
	for _, g := range []searchGroup{{"Prompts", prompts}, {"Folders", folders}, {"Collections", colls}, {"Archives", arcs}, {"Archive items", items}, {"Chats", chats}} {
		if len(g.Items) > 0 {
			v.Found.Groups = append(v.Found.Groups, g)
		}
	}
	return nil
}

// searchJump answers a search for an image or archive file name by going there, and
// true. Otherwise it says how the search goes into the history of the browser, when
// the field asked: the first search of a row is a new entry, the next ones replace it,
// so that Back leaves the results at once.
func (s *Server) searchJump(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query().Get("search")
	found, ok, err := s.st.FindUUID(q)
	if err == nil && ok {
		var to sel
		if found.Image != nil {
			if p, err := s.st.Prompt(found.Image.PromptID); err == nil {
				to = sel{Folder: p.FolderID, Prompt: p.ID, Image: found.Image.ID}
			}
		} else if found.Archive != nil {
			if a, err := s.st.Archive(found.Archive.ArchiveID); err == nil {
				to = sel{Folder: a.FolderID, Archive: a.ID, Item: found.Archive.ID}
			}
		}
		if to != (sel{}) {
			if r.Header.Get("HX-Request") != "" {
				navigate(w, to)
			} else {
				http.Redirect(w, r, to.URL(), http.StatusSeeOther)
			}
			return true
		}
	}
	if r.Header.Get("HX-Trigger-Name") == "search" {
		here := sel{Searching: true, Search: q}.URL()
		if cur, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil && cur.Query().Has("search") {
			w.Header().Set("HX-Replace-Url", here)
		} else {
			w.Header().Set("HX-Push-Url", here)
		}
	}
	return false
}

// snippet shows a Snippet of the index: escaped, with its matched words marked.
func snippet(s string) template.HTML {
	s = html.EscapeString(s)
	s = strings.ReplaceAll(s, store.MarkOn, "<mark>")
	s = strings.ReplaceAll(s, store.MarkOff, "</mark>")
	return template.HTML(s)
}
