package webui

import (
	"errors"
	"net/http"

	"github.com/skodak/sloppator/go/internal/store"
)

// Many images at once as the start images of a video prompt, from Select in the history (id) or in an
// archive (file). They keep the order in which they were picked, as that is their number (gen.TakesPictures).

// startPicture is one of them.
type startPicture struct {
	Field  string // of the form: id or file
	ID     int64
	Thumb  string
	folder int64
}

var errOnlyPictures = errors.New("a video can begin only with images, not with videos")

// startPictures are those of the request, without the videos.
func (s *Server) startPictures(r *http.Request) (out []startPicture, err error) {
	files, ids := formIDs(r, "file"), imageIDs(r)
	if n := len(files) + len(ids); n == 0 || n > maxDelete {
		return nil, errors.New("select the images first")
	}
	for _, id := range files {
		f, err := s.st.ArchiveFile(id)
		if errors.Is(err, store.ErrNotFound) || err == nil && f.Video() {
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
		if errors.Is(err, store.ErrNotFound) || err == nil && img.Video() {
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
	s.movePanel(w, r, moveTo{Video: true, Images: pics, Action: "/start-video"}, pics[0].folder)
}

// handleStartVideo puts them into a new video prompt of a folder, or into one that is there (prompt).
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
	} else {
		p, err = s.st.CreatePromptFor(formID(r, "folder"), store.MediaVideo)
	}
	if err == nil && !p.Video() {
		err = errors.New("that is not a video prompt")
	}
	if err != nil {
		fail(w, err)
		return
	}
	for _, x := range pics {
		if x.Field == "file" {
			err = s.startFromArchive(p.ID, x.ID)
		} else {
			err = s.startFrom(p.ID, x.ID)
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
	to := sel{Folder: p.FolderID, Prompt: p.ID}
	if all, _, _, err := s.st.StartImages(p.ID); err == nil && len(all) >= len(pics) {
		to.Image = all[len(all)-len(pics)].ID // the first of the new ones
	}
	navigate(w, to)
}
