package webui

// Generate: the images of a prompt, from what stands in the bar under the editor.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

// queued tells the page what was queued: a toast, and the queue topic.
func (s *Server) queued(w http.ResponseWriter, n int, media, lane string) {
	s.poke()
	s.hub.notify(event{Topic: evQueue})
	media = store.MediaWord(media)
	what := "1 " + media
	if n != 1 {
		what = strconv.Itoa(n) + " " + media + "s"
	}
	if lane == store.LaneBackground {
		what += " in the background"
	}
	say(w, "Queued "+what+"."+s.pausedNote())
}

// pausedNote tells who queues images that they have to wait.
func (s *Server) pausedNote() string {
	if s.cfg().Paused {
		return " The queue is paused."
	}
	return ""
}

// effectivePreset is the preset a prompt generates with.
func (s *Server) effectivePreset(p store.Prompt) (string, error) {
	if p.PresetName.Valid {
		return p.PresetName.String, nil
	}
	name, err := s.st.InheritedPreset(p.ID)
	if name == "" {
		name = s.cfg().DefaultName(p.Media)
	}
	return name, err
}

// seedsFrom reads the seeds controls: typed seeds win, else count random.
func seedsFrom(r *http.Request) ([]int64, error) {
	seeds, err := gen.ParseSeeds(r.PostFormValue("seeds"))
	if err != nil {
		return nil, err
	}
	if len(seeds) > 0 {
		return seeds, nil
	}
	n, _ := strconv.Atoi(r.PostFormValue("count"))
	n = max(1, min(n, 64))
	for range n {
		seeds = append(seeds, gen.RandomSeed())
	}
	return seeds, nil
}

func sizeFrom(r *http.Request) (string, error) {
	size := strings.TrimSpace(r.FormValue("size"))
	if size == "custom" {
		size = strings.ReplaceAll(strings.TrimSpace(r.FormValue("custom")), "×", "x")
		if size == "" { // two fields of the panel "Make again"
			size = strings.TrimSpace(r.FormValue("cw")) + "x" + strings.TrimSpace(r.FormValue("ch"))
		}
	}
	if size != "" && !config.ValidSize(size) {
		return "", fmt.Errorf("size %q is not WxH, e.g. 768x1344", size)
	}
	return size, nil
}

// overrideFrom reads the settings of the next images; nil when they change nothing in
// the preset.
func overrideFrom(form url.Values, preset config.Preset) (*gen.Override, error) {
	f := func(k string) string { return strings.TrimSpace(form.Get(k)) }
	o := &gen.Override{NegativePrompt: f("negative")}
	var err error
	if o.Steps, err = parseSteps(f("steps")); err != nil {
		return nil, err
	}
	if o.GuidanceScale, err = parseGuidance(f("guidance")); err != nil {
		return nil, err
	}
	if m := f("mode"); m != "" && m != preset.VideoMode() && preset.Makes() == config.Video {
		if o.Mode, err = parseMode(m); err != nil {
			return nil, err
		}
	}
	if l := f("language"); l != "" && preset.HasLanguage() && l != cmp.Or(preset.Language, config.Languages[0].ID) {
		if !slices.ContainsFunc(config.Languages, func(x config.Language) bool { return x.ID == l }) {
			return nil, errors.New("unknown language")
		}
		o.Language = l
	}
	if d := f("detail"); d != "" && preset.Makes() == config.Video {
		if d, err = parseDetail(d); err != nil {
			return nil, err
		}
		if (d == config.DetailMax) != (preset.Detail == config.DetailMax) {
			o.Detail = d
		}
	}
	paths, scales := form["lora"], form["scale"]
	has := form.Has("lonset") // the checkboxes were there; "lon" are the ticked ones
	for _, l := range preset.LoRAs {
		if on := slices.Contains(form["lon"], l.Path); !has || !slices.Contains(paths, l.Path) || on == !l.Optional {
			continue
		} else if on {
			o.On = append(o.On, l.Path)
		} else {
			o.Off = append(o.Off, l.Path)
		}
	}
	for i, p := range paths {
		if i >= len(scales) || strings.TrimSpace(scales[i]) == "" || has && !slices.Contains(form["lon"], p) {
			continue // the model's own, or not used
		}
		scale, err := number(scales[i])
		if err != nil {
			return nil, fmt.Errorf("strength of the LoRA: %w", err)
		}
		o.LoRAs = append(o.LoRAs, config.LoRA{Path: p, Scale: scale})
	}
	if o.Empty() {
		return nil, nil
	}
	return o, nil
}

// handlePromptGenerate saves the editor text as a revision when it differs
// (every image's revision is the exact text it was made from), then queues
// one job per seed. With a revision it draws that one instead.
func (s *Server) handlePromptGenerate(w http.ResponseWriter, r *http.Request) {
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
	text := formText(r)
	// An older revision is drawn as it is; the editor's text stays a draft.
	var v store.Revision
	if old := r.PostForm.Get("revision"); old != "" {
		n, _ := strconv.ParseInt(old, 10, 64)
		if v, err = s.st.Revision(n); errors.Is(err, store.ErrNotFound) || err == nil && v.PromptID != id {
			http.Error(w, "That revision is gone.", http.StatusNotFound)
			return
		} else if err != nil {
			serverError(w, err)
			return
		}
	} else if strings.TrimSpace(text) == "" {
		msg := "Write the prompt first."
		if p.Edits() {
			msg = "Write first what to change."
		}
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	size, err := sizeFrom(r)
	if err != nil {
		fail(w, err)
		return
	}
	seeds, err := seedsFrom(r)
	if err != nil {
		fail(w, err)
		return
	}
	// The preset the page shows, even if its own save is still on the way.
	if r.PostForm.Has("preset") {
		if err := s.promptPreset(&p, r.PostForm.Get("preset")); err != nil {
			fail(w, err)
			return
		}
	}
	presetName, err := s.effectivePreset(p)
	if err != nil {
		serverError(w, err)
		return
	}
	preset, err := s.cfg().Preset(p.Media, presetName)
	if err != nil {
		fail(w, err)
		return
	}
	over, err := overrideFrom(r.PostForm, preset)
	if err == nil {
		_, err = over.Apply(preset)
	}
	if err != nil {
		http.Error(w, "Settings: "+err.Error()+".", http.StatusBadRequest)
		return
	}
	spec := gen.Spec{PresetName: presetName, Override: over, Size: size}
	if p.Audio() {
		spec.Size = ""
		if spec.Seconds, _ = strconv.Atoi(r.PostForm.Get("seconds")); spec.Seconds == 0 {
			spec.Seconds = gen.Limits(preset).Default
		}
		lyrics := ""
		if p.Music() {
			if v.ID != 0 {
				text = v.Text
			}
			style, words := gen.SplitSong(text)
			if lyrics = words; strings.TrimSpace(style) == "" {
				http.Error(w, capitalize(gen.ErrNoStyle.Error())+".", http.StatusBadRequest)
				return
			}
			all, err := s.st.Sources(id)
			if err != nil {
				serverError(w, err)
				return
			}
			if x := all.First(); x != nil && gen.Limits(preset).Covers {
				if spec.Seconds = gen.CoverSeconds(x.Length); spec.Seconds == 0 {
					http.Error(w, "A cover needs an old song of at least 10 seconds.", http.StatusBadRequest)
					return
				}
				spec.SourceID, spec.Audios = x.ID, []int64{x.ID}
			}
		}
		if p.Speech() {
			spec.Voice = r.PostForm.Get("voice")
			all, err := s.st.Sources(id)
			if err != nil {
				serverError(w, err)
				return
			}
			if x := all.First(); x != nil && gen.Limits(preset).Copies {
				spec.Voice, spec.SourceID, spec.Audios = "", x.ID, []int64{x.ID}
			}
		}
		if err := gen.CheckSound(preset, spec.Seconds, lyrics); err != nil {
			http.Error(w, capitalize(err.Error())+".", http.StatusBadRequest)
			return
		}
	}
	if p.Video() {
		if spec.Seconds, _ = strconv.Atoi(r.PostForm.Get("seconds")); spec.Seconds == 0 {
			spec.Seconds = gen.DefaultSeconds
		}
		all, err := s.st.Sources(id)
		if err != nil {
			serverError(w, err)
			return
		}
		first, last := all.First(), all.Last()
		if first != nil {
			spec.SourceID = first.ID
		}
		if last != nil {
			spec.LastSourceID = last.ID
		}
		if size == "" {
			spec.Size = s.videoSize(first, last)
		}
		if x := all.Sound(); x != nil && gen.HasModes(preset) {
			spec.Audios = []int64{x.ID}
		}
		if gen.TakesPictures(preset) {
			spec.SourceID, spec.LastSourceID = 0, 0
			for _, x := range all.On() {
				switch x.UsedAs() {
				case store.MediaVideo:
					spec.Videos = append(spec.Videos, x.ID)
				case store.MediaAudio:
					spec.Audios = append(spec.Audios, x.ID)
				default:
					spec.Pictures = append(spec.Pictures, x.ID)
				}
			}
			if err := gen.CheckFollowed(preset, len(spec.Pictures), len(spec.Videos), len(spec.Audios)); err != nil {
				http.Error(w, capitalize(err.Error())+".", http.StatusBadRequest)
				return
			}
			if used := slices.Concat(spec.Pictures, spec.Videos); len(used) > 0 {
				spec.SourceID = used[0]
			}
		}
		if err := s.useFrames(&spec, all); err != nil {
			fail(w, err)
			return
		}
		if err := gen.CheckVideo(spec.Size, spec.Seconds); err != nil {
			http.Error(w, capitalize(err.Error())+".", http.StatusBadRequest)
			return
		}
	}
	if p.Edits() {
		all, err := s.st.Sources(id)
		if err != nil {
			serverError(w, err)
			return
		}
		used := all.Marked()
		if len(used) == 0 { // unmarked this moment
			http.Error(w, "Choose the image to edit first.", http.StatusBadRequest)
			return
		}
		if err := gen.CheckEdit(preset, len(used)); err != nil {
			http.Error(w, capitalize(err.Error())+".", http.StatusBadRequest)
			return
		}
		spec.Origin, spec.SourceID = gen.Edit, used[0].ID
		if len(used) > 1 {
			for _, x := range used {
				spec.Pictures = append(spec.Pictures, x.ID)
			}
		}
		if err := s.useFrames(&spec, all); err != nil {
			fail(w, err)
			return
		}
		if size == "" {
			spec.Size = gen.SizeLike(used[0].Size())
		}
	}
	if v.ID == 0 {
		if v, _, err = s.saveText(r, id); err != nil {
			fail(w, err)
			return
		}
	}
	// ASAP (ticked by default) is the priority lane; unticked queues
	// behind it, in the background lane.
	lane := store.LaneBackground
	if r.PostFormValue("asap") == "1" {
		lane = store.LanePriority
	}
	var jobs []store.NewJob
	for _, seed := range seeds {
		sp := spec
		sp.RevisionID, sp.Seed = v.ID, &seed
		jobs = append(jobs, store.NewJob{PromptID: id, Params: sp})
	}
	alone := false
	if len(jobs) == 1 {
		if alone, err = s.noOtherImages(0); err != nil {
			serverError(w, err)
			return
		}
	}
	ids, err := s.st.Enqueue(lane, jobs)
	if err != nil {
		serverError(w, err)
		return
	}
	s.queued(w, len(jobs), p.Media, lane)
	if r.PostForm.Get("dropai") == "1" { // generated instead of the answer beside it
		if err := s.dropAI(w, id, store.AskOwn, "Answer discarded."); err != nil {
			serverError(w, err)
			return
		}
		b, _ := json.Marshal(aiNote{Prompt: id})
		s.hub.notify(event{Topic: evAI, Data: string(b)})
	}
	s.settle() // a new revision, if the text changed
	if alone { // the page may wait for the result, to show it
		triggerAlso(w, "mig:await", map[string]int64{"job": ids[0]})
	}
	s.section("edstatus")(w, r)
}

// videoSize fits the image a video begins with, else the one it ends with.
func (s *Server) videoSize(first, last *store.Source) string {
	if first == nil {
		first = last
	}
	size := ""
	if first != nil {
		size = first.Size()
	}
	return gen.VideoSizeLike(size, s.cfg().SizeList())
}

// noOtherImages tells whether no image but that of job id is waiting or being made.
func (s *Server) noOtherImages(id int64) (bool, error) {
	queued, err := s.st.QueuedJobs()
	if err != nil {
		return false, err
	}
	running, err := s.st.RunningJobs()
	if err != nil {
		return false, err
	}
	for _, j := range append(queued, running...) {
		if j.ID != id && j.Lane != store.LaneChat {
			return false, nil
		}
	}
	return true, nil
}

// handleJobResult answers a page that waits for its image: the id of the image, 202
// while there is none yet, 204 when there will be none to show by itself: the job
// failed or is gone, or there is other work in the queue.
func (s *Server) handleJobResult(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	w.Header().Set("Cache-Control", "no-store")
	j, err := s.st.Job(id)
	alone := false
	if err == nil {
		alone, err = s.noOtherImages(id)
	}
	switch {
	case err != nil && !errors.Is(err, store.ErrNotFound):
		serverError(w, err)
		return
	case alone && (j.State == store.JobQueued || j.State == store.JobRunning):
		w.WriteHeader(http.StatusAccepted)
		return
	case alone && j.State == store.JobDone && j.PromptID.Valid:
		ims, err := s.st.Images(j.PromptID.Int64)
		if err != nil {
			serverError(w, err)
			return
		}
		for _, img := range ims {
			if img.JobID.Valid && img.JobID.Int64 == id {
				fmt.Fprint(w, img.ID)
				return
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
