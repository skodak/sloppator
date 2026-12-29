package webui

// The source media of a prompt, below its history: what the next results are made from (store.Source), and the
// ways to get something there.

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/pic"
	"github.com/skodak/sloppator/go/internal/store"
)

// handleSourceAdd puts an image or video into the source media: a file (images only), one of the stash or an archive item; at
// "index", else last, or into the empty place "into"; with "empty" only such a place. With "stay" the page stays as it is, else it shows it.
func (s *Server) handleSourceAdd(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var p store.Prompt
	var err error
	if strings.HasPrefix(r.URL.Path, "/prompts/") { // chosen from a list of prompts: the part worked on last
		p, err = s.st.Prompt(id)
	} else {
		p, err = s.st.PromptOfPart(store.PartID(id))
	}
	if err != nil {
		fail(w, err)
		return
	}
	x, err := s.addSource(w, r, p.Part)
	into := intoPlace(r)
	if index, nerr := strconv.Atoi(r.FormValue("index")); err == nil && nerr == nil && into == 0 {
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
	navigate(w, selOf(p).WithSource(x.ID))
}

// addSource adds what a request brings: a file, an image or video of the stash, an archive item or an empty place.
func (s *Server) addSource(w http.ResponseWriter, r *http.Request, part store.PartID) (x store.Source, err error) {
	data, name, err := uploaded(w, r)
	into := intoPlace(r)
	switch {
	case err != nil:
	case data != nil:
		if data, err = pic.PNG(data, maxStart); err == nil {
			x, err = s.st.AddSource(part, data, name, into, store.Lineage{})
		}
	case formID(r, "image") != 0:
		x, err = s.st.SourceFromImage(part, formID(r, "image"), into)
	case formID(r, "file") != 0:
		x, err = s.st.SourceFromItem(part, formID(r, "file"), into)
	case r.FormValue("empty") != "":
		x, err = s.st.AddEmpty(part)
	default:
		err = errors.New("choose an image")
	}
	return x, err
}

// intoPlace is the empty place that something is to go to, of the address or the form; 0 = none.
func intoPlace(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.FormValue("into"), 10, 64)
	return id
}

func (s *Server) handleSourcePick(w http.ResponseWriter, r *http.Request) {
	id, _ := pathPart(r)
	p, err := s.st.PromptOfPart(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Prompt, v.Into = &p, intoPlace(r)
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

// handleSourceUse marks a source as a picture, a video or a sound for the next results, or takes that mark away.
func (s *Server) handleSourceUse(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	x, err := s.sourceIn(r, id)
	if err != nil {
		fail(w, err)
		return
	}
	use := x.Use
	if use.As = r.PostFormValue("use"); use.As == "" {
		http.Error(w, "As what?", http.StatusBadRequest)
		return
	}
	if r.PostFormValue("on") != "1" {
		use.As = ""
	}
	if err := s.st.SetUse(x.Part, id, use); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

// sourceIn is a source with the marks of the part that the page shows, "part" in the address. It has to be there when the prompt has
// more than one: a guess could change the wrong one.
func (s *Server) sourceIn(r *http.Request, id int64) (store.Source, error) {
	x, err := s.st.Source(id)
	if err != nil {
		return x, err
	}
	parts, err := s.st.Parts(x.PromptID)
	if err != nil {
		return x, err
	}
	n, _ := strconv.ParseInt(r.URL.Query().Get("part"), 10, 64)
	part := store.PartID(n)
	if part == 0 && len(parts) == 1 {
		part = parts[0].ID
	}
	if !slices.ContainsFunc(parts, func(p store.Part) bool { return p.ID == part }) {
		return x, errors.New("this part of the prompt is gone: reload the page")
	}
	all, err := s.st.Sources(part)
	if i := slices.IndexFunc(all, func(x store.Source) bool { return x.ID == id }); err == nil && i >= 0 {
		return all[i], nil
	}
	return x, cmp.Or(err, store.ErrNotFound)
}

// MarksMany tells whether many sources can be marked at once: a recording or a song is made from one.
func (v view) MarksMany() bool { return v.Prompt != nil && !v.Prompt.Listens() }

// handleSourcesUse marks all sources of a prompt, or none. One that is marked keeps that.
func (s *Server) handleSourcesUse(w http.ResponseWriter, r *http.Request) {
	id, _ := pathPart(r)
	p, err := s.st.PromptOfPart(id)
	var all store.Sources
	if err == nil {
		all, err = s.st.Sources(id)
	}
	if err != nil {
		fail(w, err)
		return
	}
	if v := (view{Prompt: &p}); !v.MarksMany() {
		http.Error(w, "Here they are marked one by one.", http.StatusBadRequest)
		return
	}
	on := r.PostFormValue("on") == "1"
	for _, x := range all {
		if x.Used() == on {
			continue
		}
		if x.Use.As = ""; on {
			x.Use.As = x.FirstUse(p.Media)
		}
		if err := s.st.SetUse(id, x.ID, x.Use); err != nil {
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
	var x store.Source
	if err == nil {
		x, err = s.sourceIn(r, id)
	}
	if err == nil {
		_, err = s.st.SetFrame(x.Part, id, int(formID(r, "frame")), data)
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
		if !x.Video() || x.Use.As != store.AsPicture {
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

func (s *Server) handleSourceRename(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	s.collectionDone(w, s.st.LabelSource(id, r.PostFormValue("name")))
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
	s.sourceGone(w, r, d)
}

// handleSourceReplace puts something else into the place of a source; the notice has Undo.
func (s *Server) handleSourceReplace(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	x, err := s.sourceIn(r, id)
	var d *store.DeletedSource
	if err == nil {
		_, d, err = s.st.ReplaceSource(x.Part, id, func(part store.PartID) (store.Source, error) { return s.addSource(w, r, part) })
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.sourceGone(w, r, d)
}

// sourceGone answers with the notice. The one shown is then what replaced it, or the first one.
func (s *Server) sourceGone(w http.ResponseWriter, r *http.Request, d *store.DeletedSource) {
	if cur := parseSel(r.URL.Query()); cur.Source == d.ID { // as handleImagesDelete
		w.Header().Set("HX-Replace-Url", cur.WithSource(d.By).URL())
		w.Header().Set("HX-Trigger-After-Swap", "mig:moved")
	}
	s.settle()
	s.hub.notify(event{Topic: evQueue}) // what waited for it is gone
	v := s.baseView(r)
	ds := []*store.DeletedSource{d}
	if join := r.FormValue("join"); join != "" {
		ds = append(ds, s.srcUndo.take(join)...)
	}
	n := newUndoNotice(len(ds), nil)
	n.Replaced = !slices.ContainsFunc(ds, func(d *store.DeletedSource) bool { return d.By == 0 })
	v.Undo, v.Dialog = s.srcUndo.add(ds), n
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
	x, err := s.sourceIn(r, id)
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
	d.Rows = append(append(d.Rows, rows...), infoRow{Label: "Name", Value: orNone(x.Title())})
	if x.Label != "" && x.Name != "" {
		d.Rows = append(d.Rows, infoRow{Label: "Added as", Value: x.Name})
	}
	d.Rows = append(d.Rows, size,
		infoRow{Label: "Added", Value: x.CreatedAt.Local().Format("2 Jan 2006 15:04")}, infoRow{Label: "File", Value: x.File})
	return d, nil
}

// ---- what the page shows of them

// NoFrame tells that the browser has to make the picture of the chosen frame of a video (sources.js).
func (v view) NoFrame(x store.Source) bool {
	return x.Video() && !v.Prompt.Listens() && v.hasFrame != nil && !v.hasFrame(x)
}

// Begins is what the next video begins with; nil = nothing.
func (v view) Begins() *store.Source {
	if !v.Prompt.Video() || v.TakesPictures() {
		return nil
	}
	return v.Sources.First()
}

// EditedNext tells whether the next edit changes a copy of the image on the stage, and nothing else.
func (v view) EditedNext() bool {
	used := v.Sources.Pictures()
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

// CallName is the name of a source in the text, such as <Picture 1>, or what the next video does with it (gen.CallNames), "" = it is not used.
func (v view) CallName(x store.Source) string {
	if v.Prompt.Listens() { // the mark says it all
		return ""
	}
	return gen.CallNames(v.Preset, v.Prompt.Media, v.Sources)[x.ID]
}

// Names tells whether the text calls the sources by their numbers: for such a model and in edits.
func (v view) Names() bool { return v.Prompt.Media == store.MediaImage || v.TakesPictures() }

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
