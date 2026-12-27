package webui

// The source media of a prompt, below its history: what the next results are made from (store.Source), and the
// ways to get something there.

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/pic"
	"github.com/skodak/sloppator/go/internal/store"
)

// handleSourceAdd puts an image or video into the source media: a file (images only), one of the stash or an archive item; at
// "index", else last. With "stay" the page stays as it is, else it shows it.
func (s *Server) handleSourceAdd(w http.ResponseWriter, r *http.Request) {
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
	var x store.Source
	switch {
	case err != nil:
	case data != nil:
		if data, err = pic.PNG(data, maxStart); err == nil {
			x, err = s.st.AddSource(id, data, name, true, store.Lineage{})
		}
	case formID(r, "image") != 0:
		x, err = s.st.SourceFromImage(id, formID(r, "image"), true)
	case formID(r, "file") != 0:
		x, err = s.st.SourceFromItem(id, formID(r, "file"), true)
	default:
		err = errors.New("choose an image")
	}
	if index, nerr := strconv.Atoi(r.FormValue("index")); err == nil && nerr == nil {
		err = s.st.MoveSource(x.ID, index)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	if r.FormValue("stay") != "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	navigate(w, sel{Folder: p.FolderID, Prompt: id}.WithSource(x.ID))
}

func (s *Server) handleSourcePick(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	p, err := s.st.Prompt(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Prompt = &p
	if p.Music() {
		v.Recent, err = s.st.LastViewedSongs(recentImages)
	} else if p.Speech() {
		v.Recent, err = s.st.LastViewedVoices(recentImages)
	} else {
		v.Recent, err = s.st.LastViewedPictures(recentImages)
	}
	if err == nil && p.Video() {
		var name string
		if name, err = s.effectivePreset(p); err == nil {
			if v.Preset = s.cfg().Presets[name]; v.TakesSound() || v.TakesPictures() {
				v.Heard, err = s.st.LastViewedSounds(recentSounds)
			}
		}
	}
	if err != nil {
		serverError(w, err)
		return
	}
	s.render(w, http.StatusOK, "srcpanel", v)
}

// handleSourceUse makes the next videos begin or end with a source, or follow it, or the next images change it,
// or no more.
func (s *Server) handleSourceUse(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	x, err := s.st.Source(id)
	if err != nil {
		fail(w, err)
		return
	}
	use, on := x.Use, r.PostFormValue("on") == "1"
	switch r.PostFormValue("use") {
	case "first":
		use.First = on
	case "last":
		use.Last = on
	case "sound":
		use.Sound = on
	case "picture":
		use.Off = !on
	case "as":
		switch as := r.PostFormValue("on"); {
		case !x.Video():
			http.Error(w, "That is not a video.", http.StatusBadRequest)
			return
		case as == store.MediaVideo:
			use.As = ""
		case as == store.AsFrame, as == store.AsAudio && x.Clip.Sound:
			use.As = as
		default:
			http.Error(w, "This video has no sound.", http.StatusBadRequest)
			return
		}
	default:
		http.Error(w, "Begin or end?", http.StatusBadRequest)
		return
	}
	if err := s.st.SetUse(id, use); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

// MarksMany tells whether all sources can be marked "Use" at once: for an edit, and for a video model that follows
// them. Elsewhere one is used, or one begins and one ends the video.
func (v view) MarksMany() bool {
	return v.Prompt != nil && (v.Prompt.Media == store.MediaImage || v.Prompt.Video() && v.TakesPictures())
}

// MarkedSources counts those that are marked, where MarksMany.
func (v view) MarkedSources() (n int) {
	for _, x := range v.Sources {
		if v.Prompt.Video() && !x.Use.Off || !v.Prompt.Video() && x.Use.First {
			n++
		}
	}
	return n
}

// handleSourcesUse marks all sources of a prompt "Use", or none.
func (s *Server) handleSourcesUse(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	p, err := s.st.Prompt(id)
	var name string
	if err == nil {
		name, err = s.effectivePreset(p)
	}
	var all store.Sources
	if err == nil {
		all, err = s.st.Sources(id)
	}
	if err != nil {
		fail(w, err)
		return
	}
	v := view{Prompt: &p, Preset: s.cfg().Presets[name]}
	if !v.MarksMany() {
		http.Error(w, "Here they are marked one by one.", http.StatusBadRequest)
		return
	}
	on := r.PostFormValue("on") == "1"
	for _, x := range all {
		use := x.Use
		if p.Video() {
			use.Off = !on
		} else {
			use.First = on
		}
		if use == x.Use {
			continue
		}
		if err := s.st.SetUse(x.ID, use); err != nil {
			fail(w, err)
			return
		}
	}
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

// handleSourceFrame takes the picture of a frame of a video, which the browser made: the one chosen now.
func (s *Server) handleSourceFrame(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	data, _, err := uploaded(w, r)
	if err == nil && data == nil {
		err = errors.New("the picture of the frame is missing")
	}
	if err == nil {
		data, err = pic.PNG(data, maxStart)
	}
	if err == nil {
		_, err = s.st.SetFrame(id, int(formID(r, "frame")), data)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

// useFrames puts into a job which frames of its sources it uses. The error is for the user: a picture can still be on the way.
func (s *Server) useFrames(spec *gen.Spec, all store.Sources) error {
	for _, x := range all {
		if !x.Video() || slices.Contains(spec.Videos, x.ID) || x.ID != spec.SourceID && x.ID != spec.LastSourceID && !slices.Contains(spec.Pictures, x.ID) {
			continue
		}
		if !s.st.HasFrame(x) {
			return errors.New("the browser is still reading the frame of a source video: try again in a moment")
		}
		if spec.Frames == nil {
			spec.Frames = map[int64]int{}
		}
		spec.Frames[x.ID] = x.Use.Frame
	}
	return nil
}

func (s *Server) handleSourceMove(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	index, err := strconv.Atoi(r.PostFormValue("index"))
	if err != nil {
		http.Error(w, "Where to?", http.StatusBadRequest)
		return
	}
	if err := s.st.MoveSource(id, index); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

// handleSourceDelete deletes at once; the notice has Undo.
func (s *Server) handleSourceDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	d, err := s.st.DeleteSource(id)
	if err != nil {
		fail(w, err)
		return
	}
	if cur := parseSel(r.URL.Query()); cur.Source == id { // as handleImagesDelete
		w.Header().Set("HX-Replace-Url", cur.WithSource(0).URL())
		w.Header().Set("HX-Trigger-After-Swap", "mig:moved")
	}
	s.settle()
	s.hub.notify(event{Topic: evQueue}) // what waited for it is gone
	v := s.baseView(r)
	ds := []*store.DeletedSource{d}
	if join := r.FormValue("join"); join != "" {
		ds = append(ds, s.srcUndo.take(join)...)
	}
	v.Undo, v.Dialog = s.srcUndo.add(ds), newUndoNotice(len(ds), nil)
	s.render(w, http.StatusOK, "sourcedeleted", v)
}

// handleSourceUndo brings them back, the last deleted first, so that each finds its place.
func (s *Server) handleSourceUndo(w http.ResponseWriter, r *http.Request) {
	ds := s.srcUndo.take(r.PathValue("token"))
	if ds == nil {
		http.Error(w, "Too late to undo.", http.StatusGone)
		return
	}
	var errs []error
	for _, d := range ds {
		errs = append(errs, s.st.UndoSource(d))
	}
	s.settle()
	s.poke()
	s.hub.notify(event{Topic: evQueue})
	if err := errors.Join(errs...); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusOK) // empties the toast
}

func (s *Server) handleSourceInfo(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	x, err := s.st.Source(id)
	if err != nil {
		fail(w, err)
		return
	}
	d, err := s.sourceInfo(x)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "iteminfo", v)
}

// sourceInfo begins with what it is a copy of, and what that was made from.
func (s *Server) sourceInfo(x store.Source) (d infoDialog, err error) {
	if item := x.Lineage.Item; item != 0 {
		row := infoRow{Label: "Copy of", Value: fmt.Sprintf("archive item #%d (deleted), file %s", item, x.Lineage.ItemUUID)}
		if f, err := s.st.ArchiveFile(item); err == nil {
			if row, err = s.itemRow("Copy of", f); err != nil {
				return d, err
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return d, err
		}
		d.Rows = append(d.Rows, row)
	}
	label := fromLabel(*x.OriginOf())
	if x.Video() {
		label = "Copy of"
		d.Rows = append(d.Rows, infoRow{Label: "Frame used", Value: fmt.Sprintf("%d of %d", x.Use.Frame, x.Clip.Frames)})
	}
	rows, err := s.lineageRows(label, x.Lineage.Origin)
	if err != nil {
		return d, err
	}
	size := infoRow{Label: "Size", Value: x.Size()}
	if x.Audio() {
		size = infoRow{Label: "Length", Value: fmt.Sprintf("%.1f s", x.Length.Seconds())}
	}
	d.Rows = append(append(d.Rows, rows...), infoRow{Label: "Name", Value: orNone(x.Name)}, size,
		infoRow{Label: "Added", Value: x.CreatedAt.Local().Format("2 Jan 2006 15:04")}, infoRow{Label: "File", Value: x.File})
	return d, nil
}

// ---- what the page shows of them

// NoFrame tells that the browser has to make the picture of the chosen frame of a video (sources.js).
func (v view) NoFrame(x store.Source) bool {
	return x.Video() && !v.Prompt.Listens() && v.hasFrame != nil && !v.hasFrame(x)
}

// Begins is what the next video begins with, or the next image is a change of; nil = nothing.
func (v view) Begins() *store.Source { return v.Sources.First() }

// EditedNext tells whether the next edit changes a copy of the image on the stage, and nothing else.
func (v view) EditedNext() bool {
	used := v.Sources.Marked()
	if len(used) != 1 {
		return false
	}
	b := used[0]
	return v.Image != nil && b.Lineage.Origin != nil && b.Lineage.Origin.UUID == v.Image.UUID
}

// TakesPictures tells whether the model of the prompt follows all sources, by their numbers.
func (v view) TakesPictures() bool { return v.Prompt.Video() && gen.TakesPictures(v.Preset) }

// ToSound is what the next video is made to; nil = nothing, or the model cannot do that.
func (v view) ToSound() *store.Source {
	if v.Prompt != nil && v.Prompt.Video() && v.TakesSound() {
		return v.Sources.Sound()
	}
	return nil
}

// TakesSound tells whether the model of a video prompt can make one to a sound.
func (v view) TakesSound() bool { return gen.HasModes(v.Preset) }

// Mode is that of the next videos, where nothing is said above Generate.
func (v view) Mode() string {
	if v.ToSound() != nil {
		return gen.ModeWithSound(v.Preset)
	}
	return v.Preset.VideoMode()
}

// FitSecs is the length of a video with room for the sound it is made to, 0 = there is none.
func (v view) FitSecs() int {
	if x := v.ToSound(); x != nil {
		return gen.SoundSeconds(x.Length)
	}
	return 0
}

// Numbered tells whether the text calls the sources by their numbers: for such a model and in edits.
func (v view) Numbered() bool { return !v.Prompt.Video() && !v.Prompt.Listens() || v.TakesPictures() }

// UsedAs is what the model of the prompt gets of a source, as store.Source.UsedAs: most take only pictures.
func (v view) UsedAs(x store.Source) string {
	if v.Prompt.Listens() {
		return store.MediaAudio
	}
	if !v.TakesPictures() && !x.Audio() {
		return store.MediaImage
	}
	return x.UsedAs()
}

// CallName is the name of a source in the text, such as <Picture 1>, "" = it is not used. Pictures, videos and sounds are
// counted each on their own, in the order of the list.
func (v view) CallName(x store.Source) string {
	used, as := v.Sources.On(), v.UsedAs(x)
	if !v.Prompt.Video() {
		used = v.Sources.Marked()
	}
	n := 0
	for _, y := range used {
		if v.UsedAs(y) == as {
			n++
		}
		if x.ID == y.ID {
			return fmt.Sprintf("<%s %d>", map[string]string{store.MediaImage: "Picture", store.MediaVideo: "Video", store.MediaAudio: "Audio"}[as], n)
		}
	}
	return ""
}

// cutOf is where a video goes on from another one, for a film of the whole history (slideshow.js).
type cutOf struct {
	Video int64
	At    int // 0 = after its last frame
}

func cutFrom(img store.Image) *cutOf {
	if o := img.Lineage.Origin; img.Video() && o != nil {
		if id, at := o.Frame(); id != 0 {
			return &cutOf{id, at}
		}
	}
	return nil
}

// goesOn is the video that a prompt goes on from, by the frame it begins with; false = none, or it is deleted.
func (s *Server) goesOn(x *store.Source) (store.Image, bool) {
	if x == nil {
		return store.Image{}, false
	}
	id, _ := x.OriginOf().Frame()
	if id == 0 {
		return store.Image{}, false
	}
	img, err := s.st.Image(id)
	return img, err == nil
}
