package webui

import (
	"errors"
	"net/http"

	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

// Many at once as the source media of a video or image prompt, from Select in the history (id) or in an
// archive (file). They keep the order in which they were picked, as that is their number (gen.TakesPictures).

// startPicture is one of them.
type startPicture struct {
	Field  string // of the form: id or file
	ID     int64
	Thumb  string
	folder int64
}

var errOnlyPictures = errors.New("a video can begin only with images, not with videos")

// toImage: the same handlers make an image prompt, by their address.
func toImage(r *http.Request) bool { return r.URL.Path == "/start-image" }

// startPictures are those of the request, without what cannot be used: sounds, and for a video the videos.
func (s *Server) startPictures(r *http.Request) (out []startPicture, err error) {
	left := func(plays, audio bool) bool { return plays && (audio || !toImage(r)) }
	files, ids := formIDs(r, "file"), imageIDs(r)
	if n := len(files) + len(ids); n == 0 || n > maxDelete {
		return nil, errors.New("select the images first")
	}
	for _, id := range files {
		f, err := s.st.ArchiveFile(id)
		if errors.Is(err, store.ErrNotFound) || err == nil && left(f.Plays(), f.Audio()) {
			continue
		} else if err != nil {
			return nil, err
		}
		a, err := s.st.Archive(f.ArchiveID)
		if err != nil {
			return nil, err
		}
		out = append(out, startPicture{"file", id, "/arc/" + f.UUID + ".thumb", a.FolderID})
	}
	for _, id := range ids {
		img, err := s.st.Image(id)
		if errors.Is(err, store.ErrNotFound) || err == nil && left(img.Plays(), img.Audio()) {
			continue
		} else if err != nil {
			return nil, err
		}
		p, err := s.st.Prompt(img.PromptID)
		if err != nil {
			return nil, err
		}
		out = append(out, startPicture{"id", id, "/img/" + img.UUID + ".thumb", p.FolderID})
	}
	if len(out) == 0 {
		if toImage(r) {
			return nil, errors.New("an image cannot be made from a sound")
		}
		return nil, errOnlyPictures
	}
	return out, nil
}

func (s *Server) handleStartVideoPanel(w http.ResponseWriter, r *http.Request) {
	pics, err := s.startPictures(r)
	if err != nil {
		fail(w, err)
		return
	}
	s.movePanel(w, r, moveTo{Video: !toImage(r), Picture: toImage(r), Images: pics, Action: r.URL.Path}, pics[0].folder)
}

// handleStartVideo puts them into a new prompt of a folder, or into one that is there (prompt). For an image all are used, and for
// a video with a model that follows them; else the first is what the next video begins with, if there is no picture for that yet.
func (s *Server) handleStartVideo(w http.ResponseWriter, r *http.Request) {
	pics, err := s.startPictures(r)
	if err != nil {
		fail(w, err)
		return
	}
	var p store.Prompt
	old := formID(r, "prompt")
	if old != 0 {
		p, err = s.st.Prompt(old)
	} else if toImage(r) {
		p, err = s.st.CreateEmptyPrompt(formID(r, "folder"))
	} else {
		p, err = s.st.CreatePromptFor(formID(r, "folder"), store.MediaVideo)
	}
	if err == nil && toImage(r) && p.Media != store.MediaImage {
		err = errors.New("that is not an image prompt")
	} else if err == nil && !toImage(r) && !p.Video() {
		err = errors.New("that is not a video prompt")
	}
	if err != nil {
		fail(w, err)
		return
	}
	most := len(pics)
	if !toImage(r) {
		name, err := s.effectivePreset(p)
		var all store.Sources
		if err == nil {
			all, err = s.st.Sources(p.ID)
		}
		if err != nil {
			serverError(w, err)
			return
		}
		if !gen.TakesPictures(s.cfg().Presets[name]) {
			most = max(0, 1-len(all.Pictures()))
		}
	}
	var first store.Source
	for i, x := range pics {
		var one store.Source
		if x.Field == "file" {
			one, err = s.st.SourceFromItem(p.ID, x.ID, 0)
		} else {
			one, err = s.st.SourceFromImage(p.ID, x.ID, 0)
		}
		if i == 0 {
			first = one
		}
		if err == nil && i >= most {
			err = s.st.SetUse(one.ID, store.Use{Frame: one.Use.Frame})
		}
		if err != nil {
			if old == 0 {
				_ = s.st.DeletePrompt(p.ID) // just made, for nothing
			}
			s.settle()
			fail(w, err)
			return
		}
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID}.WithSource(first.ID))
}
