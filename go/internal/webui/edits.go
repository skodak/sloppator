package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/pic"
	"github.com/skodak/sloppator/go/internal/store"
)

// maxUpload caps an uploaded image file.
const maxUpload = 40 << 20

// maxStart is the longest side of an uploaded image to edit, as no model makes more.
const maxStart = 2048

// recentImages is how many images the page of a new edit offers.
const recentImages = 24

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

// startFrom copies an image of the stash into an edit prompt as its start.
func (s *Server) startFrom(promptID, imageID int64) error {
	img, err := s.st.Image(imageID)
	if err != nil {
		return err
	}
	if img.Video() {
		return errors.New("that works only with an image, not with a video")
	}
	data, err := os.ReadFile(filepath.Join(s.st.Dir, filepath.FromSlash(img.File)))
	if err != nil {
		return err
	}
	_, err = s.st.SetStart(promptID, data, img.ID, fmt.Sprintf("copy of image #%d", img.ID))
	return err
}

// handlePromptStart gives a new edit its image: a file or one of the stash.
func (s *Server) handlePromptStart(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.Prompt(id)
	if err != nil {
		fail(w, err)
		return
	}
	data, name, err := uploaded(w, r)
	switch {
	case err != nil:
	case data != nil:
		if data, err = pic.PNG(data, maxStart); err == nil {
			_, err = s.st.SetStart(id, data, 0, name)
		}
	case formID(r, "image") != 0:
		err = s.startFrom(id, formID(r, "image"))
	case formID(r, "file") != 0:
		err = s.startFromArchive(id, formID(r, "file"))
	default:
		err = errors.New("choose an image")
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	to := sel{Folder: p.FolderID, Prompt: id}
	if p.Video() { // the new one, beside the videos made already
		if all, _, _, err := s.st.StartImages(id); err == nil && len(all) > 0 {
			to.Image = all[len(all)-1].ID
		}
	}
	navigate(w, to)
}

// handleStartPanel asks for one more start image of a video prompt.
func (s *Server) handleStartPanel(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	p, err := s.st.Prompt(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Prompt = &p
	if v.Recent, err = s.st.LastViewedPictures(recentImages); err != nil {
		serverError(w, err)
		return
	}
	s.render(w, http.StatusOK, "startpanel", v)
}

// handleStartUse makes the next videos begin or end with a start image, or follow it, or no more.
func (s *Server) handleStartUse(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	img, err := s.st.Image(id)
	if err != nil {
		fail(w, err)
		return
	}
	use, on := img.Use(), r.PostFormValue("on") == "1"
	switch r.PostFormValue("use") {
	case "first":
		use.First = on
	case "last":
		use.Last = on
	case "picture":
		use.Off = !on
	default:
		http.Error(w, "Begin or end?", http.StatusBadRequest)
		return
	}
	if err := s.st.SetStartUse(id, use); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

// continuePanel is what the panel "Continue this video" shows.
type continuePanel struct {
	Video store.Image
	Info  gen.VideoInfo
	URL   string // of the prompt that goes on from it already, "" = none
}

// overlap is how many frames the slider leaves after the one that the next video begins with: only a suggestion. Both
// videos show those, so there is something to compare in the ghost view, and the last frames of a clip can be its worst.
const overlap = 5

func (d continuePanel) Begin() int { return max(1, d.Info.Frames-overlap) }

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

// handleVideoContinue makes a new prompt for what comes after a video, or with "here" goes on in the same.
// It begins with a frame of it, the last or another, which the browser sends (video.js).
func (s *Server) handleVideoContinue(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	data, _, err := uploaded(w, r)
	if err != nil {
		fail(w, err)
		return
	}
	img, data, at, err := s.frameOf(id, data, int(formID(r, "frame")))
	if err != nil {
		fail(w, err)
		return
	}
	if r.PostFormValue("here") != "" {
		p, err := s.st.Prompt(img.PromptID)
		if err == nil {
			img, err = s.st.ContinueHere(img, data, at)
		}
		if err != nil {
			fail(w, err)
			return
		}
		s.settle()
		navigate(w, sel{Folder: p.FolderID, Prompt: p.ID, Image: img.ID})
		return
	}
	preset := img.PresetName
	if _, err := s.cfg().Preset(config.Video, preset); err != nil {
		preset = ""
	}
	p, err := s.st.ContinueVideo(img, data, at, preset)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	navigate(w, sel{Folder: p.FolderID, Prompt: p.ID})
}

// frameOf checks a frame of a video that the browser sent as a picture. at is its number as in store.StartUse.
func (s *Server) frameOf(videoID int64, picture []byte, frame int) (video store.Image, data []byte, at int, err error) {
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
		return video, nil, 0, err
	}
	var info gen.VideoInfo
	_ = json.Unmarshal(video.Settings, &info)
	switch {
	case frame < 1 || frame > info.Frames:
		return video, nil, 0, errors.New("the video has no such frame")
	case frame == info.Frames:
		frame = 0 // the last one
	}
	return video, data, frame, nil
}

// toVideo: the same handlers also make a video that begins with an image, by their address.
func toVideo(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/video") }

// newFrom makes the prompt for an edit of an image, or for a video that begins with one.
func (s *Server) newFrom(r *http.Request) (store.Prompt, error) {
	if toVideo(r) {
		return s.st.CreatePromptFor(formID(r, "folder"), store.MediaVideo)
	}
	return s.st.CreateEditPrompt(formID(r, "folder"))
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
	p, err := s.newFrom(r)
	if err != nil {
		fail(w, err)
		return
	}
	if err = s.startFrom(p.ID, id); err == nil && p.Edits() && from.PresetName.Valid {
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

func (s *Server) handleImageBase(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.st.SetBase(id); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	s.section("stage")(w, r)
}

// errNotDrawn refuses to redraw an edit: its text does not describe the image.
var errNotDrawn = errors.New("edited images cannot be redrawn: edit them once more")

// errNoSource refuses to make an edit again when the image it changed is gone.
var errNoSource = errors.New("the image this edit changed is deleted: it cannot be made again")

// againable tells whether the panel of the slot machine icon works on img: every image but a
// start, and an edit only while the image it changed is still there.
func againable(img store.Image) error {
	switch {
	case img.Video():
		return errors.New("a video cannot be made again yet: generate it from its text")
	case img.Origin == "start":
		return errNotDrawn
	case img.Origin == "edit" && !img.SourceImageID.Valid:
		return errNoSource
	}
	return nil
}

func redrawable(img store.Image) error {
	if img.Origin == "start" || img.Origin == "edit" {
		return errNotDrawn
	}
	return nil
}

// HasText tells whether a text is saved.
func (v view) HasText() bool { return v.Current != nil && v.Current.Number > 0 }

// Texts are the revisions that have a text: not the start of an edit.
func (v view) Texts() []revisionItem {
	var out []revisionItem
	for _, rev := range v.Revisions {
		if rev.Number > 0 {
			out = append(out, rev)
		}
	}
	return out
}
