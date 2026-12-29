package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/pic"
	"github.com/skodak/sloppator/go/internal/store"
)

// maxUpload caps an uploaded image file.
const maxUpload = 40 << 20

// maxStart is the longest side of an uploaded source image, as no model makes more.
const maxStart = 2048

// recentImages is how many images "Add…" of the source media offers.
const recentImages = 24

// recentSounds is the same for sounds, which are above the images: two rows.
const recentSounds = 10

// uploaded reads the image file sent with a form (multipart "file"); no data if there
// is none. The error is for the user.
func uploaded(w http.ResponseWriter, r *http.Request) (data []byte, name string, err error) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		return nil, "", nil
	}
	tooBig := errors.New("the upload is too big (40 MB at most) or broken")
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return nil, "", tooBig
	}
	f, hdr, err := r.FormFile("file")
	if errors.Is(err, http.ErrMissingFile) {
		return nil, "", nil
	} else if err != nil {
		return nil, "", tooBig
	}
	defer f.Close()
	if data, err = io.ReadAll(io.LimitReader(f, maxUpload+1)); err != nil || len(data) > maxUpload {
		return nil, "", tooBig
	}
	if err := pic.Check(data); err != nil {
		return nil, "", err
	}
	return data, filepath.Base(hdr.Filename), nil
}

// continuePanel is what the panel "Continue this video" shows.
type continuePanel struct {
	Video store.Image
	Info  gen.VideoInfo
	URL   string // of the prompt that goes on from it already, "" = none
}

func (d continuePanel) Begin() int { return max(1, d.Info.Frames-store.Overlap) }

func (s *Server) handleContinuePanel(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	img, err := s.st.Image(id)
	if err == nil && !img.Video() {
		err = errors.New("only a video can be continued")
	}
	if err != nil {
		fail(w, err)
		return
	}
	d := continuePanel{Video: img}
	if err := json.Unmarshal(img.Settings, &d.Info); err != nil {
		serverError(w, err)
		return
	}
	if p, err := s.st.ContinuedIn(img); err == nil {
		d.URL = sel{Folder: p.FolderID, Prompt: p.ID}.URL()
	} else if !errors.Is(err, store.ErrNotFound) {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	if r.URL.Query().Has("frame") { // only that, for "New prompt from this" of a chat
		s.render(w, http.StatusOK, "continueframe", v)
		return
	}
	s.render(w, http.StatusOK, "continuepanel", v)
}

// handleVideoContinue makes a new prompt for what comes after a video, or with "here" goes on in the same. It begins with a frame
// near its end; which one is chosen there.
func (s *Server) handleVideoContinue(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	img, err := s.st.Image(id)
	if err == nil && !img.Video() {
		err = errors.New("only a video can be continued")
	}
	if err != nil {
		fail(w, err)
		return
	}
	var p store.Prompt
	var x store.Source
	if r.PostFormValue("here") != "" {
		var name string
		if p, err = s.activeFor(r, img); err == nil {
			name, err = s.effectivePreset(p)
		}
		if err == nil {
			x, err = s.st.ContinueHere(p.Part, img, !gen.TakesPictures(s.cfg().Presets[name]))
		}
	} else {
		preset := img.PresetName
		if _, err := s.cfg().Preset(config.Video, preset); err != nil {
			preset = ""
		}
		d := continuePanel{Video: img}
		_ = json.Unmarshal(img.Settings, &d.Info)
		if p, err = s.st.ContinueVideo(img, nil, d.Begin(), preset); err == nil {
			var all store.Sources
			if all, err = s.st.Sources(p.Part); all.First() != nil {
				x = *all.First()
			}
		}
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, selOf(p).WithSource(x.ID))
}

// frameOf checks a frame of a video that the browser sent as a picture.
func (s *Server) frameOf(videoID int64, picture []byte, frame int) (video store.Image, data []byte, err error) {
	video, err = s.st.Image(videoID)
	if err == nil && !video.Video() {
		err = errors.New("only a video can be continued")
	}
	if err == nil && picture == nil {
		err = errors.New("the frame is missing")
	}
	if err == nil {
		data, err = pic.PNG(picture, maxStart)
	}
	if err != nil {
		return video, nil, err
	}
	var info gen.VideoInfo
	_ = json.Unmarshal(video.Settings, &info)
	if frame < 1 || frame > info.Frames {
		return video, nil, errors.New("the video has no such frame")
	}
	return video, data, nil
}

var errNotPicture = errors.New("that works only with an image: a video or sound goes into the source media of a prompt")

// toVideo: the same handlers also make a video that begins with an image, by their address.
func toVideo(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/video") }

// newFrom makes the prompt for an edit of an image, or for a video that begins with one.
func (s *Server) newFrom(r *http.Request) (store.Prompt, error) {
	if toVideo(r) {
		return s.st.CreatePromptFor(formID(r, "folder"), store.MediaVideo)
	}
	return s.st.CreateEmptyPrompt(formID(r, "folder"))
}

// handleImageEditPanel asks for the folder of a new edit of an image, or a video of it.
func (s *Server) handleImageEditPanel(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	img, err := s.st.Image(id)
	if err != nil {
		fail(w, err)
		return
	}
	from, err := s.st.Prompt(img.PromptID)
	if err != nil {
		fail(w, err)
		return
	}
	s.movePanel(w, r, moveTo{Edit: "/img/" + img.UUID + ".thumb", Video: toVideo(r), Field: "image", ID: id, Action: r.URL.Path}, from.FolderID)
}

// handleImageEdit makes a new edit of an image, last in the folder chosen and with the same
// model preset, or a video prompt that begins with it.
func (s *Server) handleImageEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	if err != nil {
		fail(w, err)
		return
	}
	from, err := s.st.Prompt(img.PromptID)
	if err != nil {
		fail(w, err)
		return
	}
	if img.Plays() {
		fail(w, errNotPicture)
		return
	}
	p, err := s.newFrom(r)
	if err != nil {
		fail(w, err)
		return
	}
	if _, err = s.st.SourceFromImage(p.Part, id, 0); err == nil && !toVideo(r) && from.PresetName.Valid {
		err = s.st.SetPromptPreset(p.ID, from.PresetName.String)
	}
	if err != nil {
		_ = s.st.DeletePrompt(p.ID) // just made, for nothing
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
}

// handleImageBase makes the next edits of an image's prompt change it alone, or rather a copy among the source media.
func (s *Server) handleImageBase(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	var p store.Prompt
	if err == nil {
		p, err = s.activeFor(r, img)
	}
	if err == nil {
		_, err = s.st.EditNext(p.Part, id)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	s.section("stage")(w, r)
}

// errNotDrawn refuses to redraw an edit: its text does not describe the image.
var errNotDrawn = errors.New("edited images cannot be redrawn: edit them once more")

// errNoSource refuses to make an edit again when an image it was made from is gone.
var errNoSource = errors.New("an image this edit was made from is deleted: it cannot be made again")

// againable tells whether the panel of the slot machine icon works on img: every image, but
// an edit only while the images it was made from are still there.
func (s *Server) againable(img store.Image) error {
	switch {
	case img.Plays():
		return fmt.Errorf("a %s cannot be made again yet: generate it from its text", store.MediaWord(img.Media))
	case img.Origin == "edit" && !img.SourceImageID.Valid && !img.SourceID.Valid:
		return errNoSource
	}
	_, _, refs, err := mlx.ParseStored(img.Request)
	for _, r := range refs {
		if _, err := s.st.Source(r.Source); errors.Is(err, store.ErrNotFound) {
			return errNoSource
		} else if err != nil {
			return err
		}
	}
	return err
}

func redrawable(img store.Image) error {
	if img.Origin == "edit" {
		return errNotDrawn
	}
	return nil
}

// HasText tells whether a text is saved.
func (v view) HasText() bool { return v.Current != nil }
