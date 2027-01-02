package webui

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// likeImage is what the browser fills into the bar of a new prompt that starts from an
// image: the settings of the image where they are not those of its model preset.
type likeImage struct {
	Part     store.PartID      `json:"part"` // the only one of the new prompt
	URL      string            `json:"url"`
	Seed     string            `json:"seed"`
	Size     string            `json:"size,omitempty"`
	Seconds  int               `json:"seconds,omitempty"`  // of a video or sound
	Advanced map[string]string `json:"advanced,omitempty"` // by name of the field
	Scales   map[string]string `json:"scales,omitempty"`   // of LoRAs, by path
	Switch   map[string]string `json:"switch,omitempty"`   // LoRAs "on" or "off" where the preset has it otherwise, by path
	Say      string            `json:"say,omitempty"`      // what could not be kept
}

// settingsOf tells how to get the settings of the image from its model preset as it is now.
func settingsOf(img store.Image, p config.Preset) (l likeImage) {
	l.Seed, l.Size = strconv.FormatInt(img.Seed, 10), img.Size
	l.Advanced, l.Scales, l.Switch = map[string]string{}, map[string]string{}, map[string]string{}
	var lost []string
	if p.Model != img.Model {
		lost = append(lost, "the model")
	}
	if img.Steps != p.Steps {
		if img.Steps == 0 {
			lost = append(lost, "the steps")
		} else {
			l.Advanced["steps"] = strconv.Itoa(img.Steps)
		}
	}
	if g := img.GuidanceScale; g == nil && p.GuidanceScale != nil {
		lost = append(lost, "the guidance")
	} else if g != nil && (p.GuidanceScale == nil || *g != *p.GuidanceScale) {
		l.Advanced["guidance"] = num(*g)
	}
	if img.NegativePrompt != p.NegativePrompt {
		// The field is trimmed, and empty it means the model's own.
		if n := img.NegativePrompt; n == "" || n != strings.TrimSpace(n) || strings.ContainsAny(n, "\r\n") {
			lost = append(lost, "the negative prompt")
		} else {
			l.Advanced["negative"] = n
		}
	}
	lost = append(lost, condOf(img, p, l.Advanced)...)
	own := imageLoRAs(img)
	if at, ok := inOrder(own, p.LoRAs); !ok {
		lost = append(lost, "the LoRAs")
	} else {
		for i, x := range p.LoRAs {
			if k := at[i]; k < 0 {
				if !x.Optional {
					l.Switch[x.Path] = "off"
				}
			} else {
				if x.Optional {
					l.Switch[x.Path] = "on"
				}
				if own[k].Scale != x.Scale {
					l.Scales[x.Path] = num(own[k].Scale)
				}
			}
		}
	}
	if len(lost) > 0 {
		l.Say = "Its model preset is different now. Not kept: " + strings.Join(lost, ", ") + "."
	}
	return l
}

// condOf puts the global gain and the layer weights of the image into the fields where they are not the
// preset's, and tells what cannot be. Empty, they are the preset's, so 1 is typed for the model's own.
func condOf(img store.Image, p config.Preset, fields map[string]string) (lost []string) {
	req, _, _, err := mlx.ParseStored(img.Request)
	if err != nil {
		return nil
	}
	n := p.CondLayers()
	gain, weights := gen.Cond(p)
	if g := req.CondGain; !(g == nil && gain == nil || g != nil && gain != nil && *g == *gain) {
		switch {
		case n == 0:
			lost = append(lost, "the global gain")
		case g == nil:
			fields["gain"] = "1"
		default:
			fields["gain"] = num(*g)
		}
	}
	if w := req.CondWeights; !slices.Equal(w, weights) {
		switch {
		case n == 0 || w != nil && len(w) != n:
			lost = append(lost, "the layer weights")
		case w == nil:
			fields["weights"] = strings.TrimSuffix(strings.Repeat("1, ", n), ", ")
		default:
			fields["weights"] = nums(w)
		}
	}
	return lost
}

// maxLikeHistory is how much of the history the panel offers, the newest.
const maxLikeHistory = 60

// likeItem is something that the new prompt can take along into its source media.
type likeItem struct {
	Key    string // of the form: s and the id of a source, or i and that of an image or video
	Thumb  string
	Mark   string // what it was for the image
	Note   string
	Video  bool
	Sound  bool
	Ticked bool
	end    bool // a video ended with it
	take   store.Take
}

// likePanel is what the panel "Fork prompt" shows.
type likePanel struct {
	Image         store.Image
	Rev           string // or a revision, with nothing but its text: then Image has only the media
	Action        string
	Used, Others  []likeItem // the source media that it was made from (of a revision: marked now), and those that it was not
	History       []likeItem // the image itself first
	Gone          int        // sources that were used and are nowhere any more
	Voice         bool       // the next recording copies the voice of one
	Cover         bool       // the next song is a cover of one
	Begins, Names bool       // the next result begins with one, or its text calls them by their names
	from          string     // the size of the first that was used
}

// usedSource is a source that an image or video was made from, with what it was for it.
type usedSource struct {
	id   int64
	use  store.Use
	mark string
}

// listenMark says what a recording or a song does with its source.
func listenMark(media string) string {
	if media == store.MediaMusic {
		return "Cover"
	}
	return "Voice"
}

// sentSources reads them from what was sent, in the order of their numbers.
func sentSources(img store.Image) (out []usedSource) {
	if img.Audio() {
		if id := mlx.SoundSource(img.Request); id != 0 {
			return []usedSource{{id, store.Use{As: store.AsSound}, listenMark(img.Media)}}
		}
		return nil
	}
	if !img.Video() {
		_, first, more, err := mlx.ParseStored(img.Request)
		if err != nil || first.ID() == 0 || first.Source == 0 && !img.SourceID.Valid {
			return nil // drawn from the text, or from a result
		}
		for i, r := range append([]mlx.Ref{first}, more...) {
			out = append(out, usedSource{r.ID(), store.Use{As: store.AsPicture, Frame: r.Frame}, fmt.Sprintf("<Picture %d>", i+1)})
		}
		return out
	}
	frames := mlx.VideoFrames(img.Request)
	first, last := mlx.VideoImages(img.Request)
	sound := mlx.VideoSound(img.Request)
	for _, u := range []usedSource{{first, store.Use{As: store.AsPicture, Frame: frames[first]}, "Start"}, {last, store.Use{As: store.AsPicture, Frame: frames[last]}, "End"},
		{sound, store.Use{As: store.AsSound}, "Sound"}} { // an old one can be several of them
		if u.id != 0 {
			out = append(out, u)
		}
	}
	pictures, videos, audios := mlx.VideoRefs(img.Request)
	for i, id := range pictures {
		out = append(out, usedSource{id, store.Use{As: store.AsPicture, Frame: frames[id]}, fmt.Sprintf("<Picture %d>", i+1)})
	}
	for i, id := range videos {
		out = append(out, usedSource{id, store.Use{As: store.AsVideo}, fmt.Sprintf("<Video %d>", i+1)})
	}
	for i, id := range audios {
		out = append(out, usedSource{id, store.Use{As: store.AsSound}, fmt.Sprintf("<Audio %d>", i+1)})
	}
	return out
}

func sourceItem(x store.Source) likeItem {
	return likeItem{Key: "s" + strconv.FormatInt(x.ID, 10), Thumb: x.ThumbURL(), Video: x.Video(), Sound: x.Audio(), Note: x.Title(), take: store.Take{Source: x.ID}}
}

func imageItem(img store.Image) likeItem {
	return likeItem{Key: "i" + strconv.FormatInt(img.ID, 10), Thumb: "/img/" + img.UUID + ".thumb", Video: img.Video(), Sound: img.Audio(), take: store.Take{Image: img.ID}}
}

// stillThere finds a deleted source by what is known of it: what it was a copy of, or that in turn.
func (s *Server) stillThere(o *store.Origin) (it likeItem, size string, ok bool) {
	for at := 0; o != nil; o = o.From {
		if at == 0 {
			at = o.At
		}
		if o.Made == "start" {
			if x, err := s.st.Source(o.Drip); err == nil {
				return sourceItem(x), x.Size(), true
			}
			continue
		}
		img, err := s.st.Image(o.Drip)
		if err != nil {
			return it, "", false
		}
		it = imageItem(img)
		it.take.Use.Frame = at
		return it, img.Size, true
	}
	return it, "", false
}

func (s *Server) likeOf(img store.Image) (d likePanel, err error) {
	d.Image, d.Action = img, "/images/"+strconv.FormatInt(img.ID, 10)+"/like"
	all, err := s.sourcesFor(img)
	if err != nil {
		return d, err
	}
	follows := img.Video() && gen.TakesPictures(s.cfg().Presets[img.PresetName])
	d.Begins, d.Names = img.Video() && !follows, follows || !img.Plays()
	d.Voice, d.Cover = img.Media == store.MediaSpeech, img.Media == store.MediaMusic
	seen := map[string]bool{}
	for _, u := range sentSources(img) {
		var it likeItem
		size := ""
		if i := slices.IndexFunc(all, func(x store.Source) bool { return x.ID == u.id }); i >= 0 {
			it, size = sourceItem(all[i]), all[i].Size()
			it.take.Use.Frame = all[i].Use.Frame
		} else {
			var ok bool
			if it, size, ok = s.stillThere(img.Lineage.Of(u.id)); !ok {
				d.Gone++
				continue
			}
			if u.use.Frame == 0 && it.Video && u.use.As == store.AsPicture {
				u.use.Frame = it.take.Use.Frame
			}
		}
		if len(d.Used) == 0 {
			d.from = size
		}
		if u.use.Frame > 0 {
			it.Note = fmt.Sprintf("Frame %d of a video", u.use.Frame)
		}
		if u.use.Frame == 0 { // not needed for it, but what the thumbnail shows
			u.use.Frame = it.take.Use.Frame
		}
		it.Mark, it.Ticked, it.end, it.take.Use = u.mark, true, u.mark == "End", u.use
		if seen[it.Key] { // used in two ways
			it.Key += "-" + strconv.Itoa(len(d.Used))
		}
		seen[it.Key] = true
		d.Used = append(d.Used, it)
	}
	err = s.addLike(&d, all, seen)
	if len(d.History) > 0 && d.History[0].take.Image == img.ID {
		d.History[0].Mark = "This one"
	}
	return d, err
}

// sourcesFor are the source media of the prompt of an image, with the marks of its part.
func (s *Server) sourcesFor(img store.Image) (store.Sources, error) {
	rev, err := s.st.Revision(img.RevisionID)
	if err != nil {
		return nil, err
	}
	return s.st.Sources(rev.PartID)
}

// addLike adds what was not used: the rest of the source media, and the history, the image itself first.
func (s *Server) addLike(d *likePanel, all store.Sources, seen map[string]bool) error {
	img := d.Image
	if img.Media == store.MediaAudio { // made from its text alone
		return nil
	}
	for _, x := range all {
		it := sourceItem(x)
		if seen[it.Key] || x.Empty() {
			continue
		}
		it.take.Use.Frame = x.Use.Frame
		if d.Names { // else what is there does it already
			it.take.Use.As = cmp.Or(x.Use.As, x.FirstUse(img.Media))
		}
		d.Others = append(d.Others, it)
	}
	history, err := s.st.Images(img.PromptID)
	if err != nil {
		return err
	}
	if img.ID != 0 {
		history = append([]store.Image{img}, history...)
	}
	for _, x := range history {
		it := imageItem(x)
		if seen[it.Key] || len(d.History) == maxLikeHistory {
			continue
		}
		seen[it.Key] = true
		it.take.Use.As = store.AsPicture
		if it.Sound {
			it.take.Use.As = store.AsSound
		}
		d.History = append(d.History, it)
	}
	return nil
}

// likeRevision is the same for the text of a revision: ticked are the source media it uses, those in use now if that is not known.
func (s *Server) likeRevision(id int64) (d likePanel, rev store.Revision, err error) {
	if rev, err = s.st.Revision(id); err != nil {
		return d, rev, err
	}
	p, err := s.st.PromptOfPart(rev.PartID)
	if err != nil {
		return d, rev, err
	}
	all, err := s.st.Sources(p.Part)
	if err != nil {
		return d, rev, err
	}
	name, err := s.effectivePreset(p)
	if err != nil {
		return d, rev, err
	}
	d.Image, d.Rev, d.Action = store.Image{PromptID: p.ID, Media: p.Media}, rev.Label(), "/revisions/"+strconv.FormatInt(id, 10)+"/like"
	v := view{Prompt: &p, Sources: all, Preset: s.cfg().Presets[name]}
	d.Begins, d.Names, d.Voice, d.Cover = p.Video() && !v.Names(), v.Names(), p.Speech(), p.Music()
	seen := map[string]bool{}
	uses, names, used := all, map[int64]string{}, store.Selection(nil)
	if rev.Known {
		uses, used = rev.Uses.In(all)
	}
	if len(used) == 0 {
		names = gen.CallNames(v.Preset, p.Media, uses)
	}
	for _, x := range uses.Used() {
		it := sourceItem(x)
		it.Mark, it.Ticked, it.take.Use = names[x.ID], true, x.Use
		it.end = it.Mark == "End"
		seen[it.Key] = true
		d.Used = append(d.Used, it)
	}
	for _, e := range used { // gone, or another one is in its place
		it, _, ok := s.stillThere(&store.Origin{Made: "start", Drip: e.Source, UUID: e.UUID, At: e.Lineage.At, From: e.Lineage.Origin})
		if !ok || seen[it.Key] {
			d.Gone++
			continue
		}
		it.Ticked, it.take.Use = true, store.Use{As: e.As, Frame: cmp.Or(e.Frame, it.take.Use.Frame)}
		seen[it.Key] = true
		d.Used = append(d.Used, it)
	}
	return d, rev, s.addLike(&d, all, seen)
}

func (s *Server) handleRevisionLikePanel(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	d, _, err := s.likeRevision(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "likepanel", v)
}

// handleRevisionLike: the settings are what is beside Generate, which only the browser knows.
func (s *Server) handleRevisionLike(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "The form is broken.", http.StatusBadRequest)
		return
	}
	d, rev, err := s.likeRevision(id)
	if err != nil {
		fail(w, err)
		return
	}
	p, err := s.st.PromptFromRevision(rev, d.takes(r.PostForm["take"])...)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(likeImage{Part: p.Part, URL: sel{Folder: p.FolderID, Prompt: p.ID}.URL()})
}

// takes are the things ticked, as the new prompt is to use them, in their order. A video begins with the first one from the history, which
// goes before the others then; one that only ends with something gets an empty place to begin with.
func (d likePanel) takes(keys []string) (out []store.Take) {
	one := d.Begins || d.Voice || d.Cover
	i := slices.IndexFunc(d.History, func(it likeItem) bool { return slices.Contains(keys, it.Key) })
	starts, ends := one && i >= 0, false
	if starts {
		out = append(out, d.History[i].take)
	}
	for _, it := range d.Used {
		if !slices.Contains(keys, it.Key) {
			continue
		}
		t := it.take
		if one && i >= 0 && !it.end && (t.Use.As == store.AsPicture || !d.Begins) { // that one is there instead
			if t.Use.As = ""; it.Thumb == "" {
				continue
			}
		}
		if d.Begins && t.Use.As == store.AsPicture && !it.end {
			starts = true
		}
		ends = ends || it.end
		out = append(out, t)
	}
	for _, it := range d.Others {
		if slices.Contains(keys, it.Key) {
			out = append(out, it.take)
		}
	}
	for n, it := range d.History {
		if one && n == i || !slices.Contains(keys, it.Key) {
			continue
		}
		if one {
			it.take.Use.As = ""
		}
		out = append(out, it.take)
	}
	if ends && !starts {
		out = append([]store.Take{{Use: store.Use{As: store.AsPicture}}}, out...)
	}
	return out
}

func (s *Server) handleImageLikePanel(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	img, err := s.st.Image(id)
	if err != nil {
		fail(w, err)
		return
	}
	d, err := s.likeOf(img)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "likepanel", v)
}

// handleImageLike makes a new prompt from the text of an image or video and what was ticked ("take"), and answers with the
// settings to generate it again, to go on from there.
func (s *Server) handleImageLike(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	if err == nil && img.Prompt == "" {
		err = errors.New("nothing is known about its text")
	}
	if err != nil {
		fail(w, err)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "The form is broken.", http.StatusBadRequest)
		return
	}
	name := img.PresetName
	preset, known := s.cfg().Presets[name]
	if !known {
		name = ""
	}
	d, err := s.likeOf(img)
	if err != nil {
		serverError(w, err)
		return
	}
	p, err := s.st.PromptFromImage(img, name, d.takes(r.PostForm["take"])...)
	if err != nil {
		fail(w, err)
		return
	}
	var out likeImage
	switch {
	case !known && img.Audio():
		out = likeImage{Seed: strconv.FormatInt(img.Seed, 10), Size: mlx.SoundVoice(img.Request), Seconds: mlx.SoundSeconds(img.Request), Say: "The model preset " + img.PresetName + " is not in Settings any more: another one is used."}
	case !known:
		out = likeImage{Seed: strconv.FormatInt(img.Seed, 10), Size: img.Size, Say: "The model preset " + img.PresetName + " is not in Settings any more: another one is used."}
	case img.Audio():
		out = settingsOf(img, preset)
		out.Size, out.Seconds = mlx.SoundVoice(img.Request), mlx.SoundSeconds(img.Request) // the voice is in the place of the size
		if l := mlx.SoundLanguage(img.Request); l != "" && l != cmp.Or(preset.Language, config.Languages[0].ID) {
			out.Advanced["language"] = l
		}
	case img.Video():
		out = videoSettingsOf(img, preset)
	default:
		out = settingsOf(img, preset)
	}
	if img.Video() {
		var c store.ClipInfo
		if _ = json.Unmarshal(img.Settings, &c); c.FPS > 0 {
			out.Seconds = min(gen.MaxSeconds, max(1, (c.Frames+c.FPS/2)/c.FPS))
		}
	} else if d.from != "" && img.Size == gen.SizeLike(d.from) {
		out.Size = "" // like the image
	}
	out.Part, out.URL = p.Part, sel{Folder: p.FolderID, Prompt: p.ID}.URL()
	s.settle()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// videoSettingsOf is settingsOf for what is offered for videos.
func videoSettingsOf(img store.Image, p config.Preset) likeImage {
	q := p
	q.Steps, q.GuidanceScale, q.NegativePrompt = img.Steps, img.GuidanceScale, img.NegativePrompt
	l := settingsOf(img, q)
	if gen.HasModes(p) {
		if mode := cmp.Or(mlx.VideoPipeline(img.Request), config.OneStage); mode != p.VideoMode() {
			l.Advanced["mode"] = mode
		}
	}
	if pictures, _, _ := mlx.VideoRefs(img.Request); gen.TakesPictures(p) && len(pictures) > 0 {
		if detail := cmp.Or(mlx.VideoRefSize(img.Request), config.DetailMatch); detail != cmp.Or(p.Detail, config.DetailMatch) {
			l.Advanced["detail"] = detail
		}
	}
	return l
}
