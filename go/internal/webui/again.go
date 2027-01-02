package webui

// The panel "Make this image again": Redraw and Generate image (gen.Regenerate).

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

func orOwn(ok bool, v string) string {
	if ok {
		return v
	}
	return "model's"
}

func numPtr(f *float64) string {
	if f == nil {
		return ""
	}
	return num(*f)
}

// redrawDialog fills the panel "Make again".
type redrawDialog struct {
	Image    store.Image
	Info     infoDialog   // its details, shown beside the settings
	Guidance string       // of the image, "" = the model's own
	W, H     string       // of the image, to start a custom size from
	Sizes    []string     // the list, without the image's own
	Pick     string       // what was clicked: "model" and "again" (the strength) get the focus, "lora" and "settings" open Generate image
	Edit     bool         // only Generate image: an edit is not redrawn
	Models   []againModel // for Generate image: the image's own first
}

// againModel is a model preset to make an image again with, and what choosing it
// puts into the fields of Generate image.
type againModel struct {
	Name, Label               string // Name "": the image's own request, as it was
	Steps, Guidance, Negative string
	LoRAs                     []loraRow // that it would use, to change their strengths
}

func loraRows(ls []config.LoRA) []loraRow {
	var out []loraRow
	for _, l := range ls {
		out = append(out, loraRow{l.Path, num(l.Scale), l.Note, l.Optional})
	}
	return out
}

func imageLoRAs(img store.Image) []config.LoRA {
	var out []config.LoRA
	for _, l := range img.LoRAs {
		out = append(out, config.LoRA{Path: l.Path, Scale: l.Scale})
	}
	return out
}

// againLoRAs are the LoRAs to choose from when img is made again with the model preset
// name, "" for its own request; Optional ones are not ticked. The image's are, with their
// strengths, for its own request or when the preset uses the same ones; else the preset's own.
func againLoRAs(cfg *config.Config, img store.Image, name string) []config.LoRA {
	own := imageLoRAs(img)
	p := cfg.Presets[name]
	if name == "" {
		if p = cfg.Presets[img.PresetName]; p.Model != img.Model {
			return own // nothing known to fit
		}
		return withOthers(own, p.LoRAs)
	}
	paths := func(ls []config.LoRA) []string {
		var out []string
		for _, l := range ls {
			out = append(out, l.Path)
		}
		slices.Sort(out)
		return out
	}
	if slices.Equal(paths(own), paths(p.Used())) {
		return withOthers(own, p.LoRAs)
	}
	return slices.Clone(p.LoRAs)
}

// inOrder finds the LoRAs used in a preset's list: for each of the list the index of the
// one used, or -1. ok is false when they are not all there in that order.
func inOrder(used, list []config.LoRA) (at []int, ok bool) {
	k := 0
	for _, l := range list {
		if k < len(used) && used[k].Path == l.Path {
			at = append(at, k)
			k++
		} else {
			at = append(at, -1)
		}
	}
	return at, k == len(used)
}

// withOthers are the LoRAs used and, as optional, the others of a preset's list; in the
// order of the list where that keeps the order of those used.
func withOthers(used, list []config.LoRA) []config.LoRA {
	out := slices.Clone(list)
	if at, ok := inOrder(used, list); ok {
		for i, k := range at {
			if out[i].Optional = k < 0; k >= 0 {
				out[i].Scale = used[k].Scale
			}
		}
		return out
	}
	out = slices.Clone(used)
	for _, l := range list {
		if i := slices.IndexFunc(used, func(x config.LoRA) bool { return x.Path == l.Path }); i >= 0 {
			out[i].Note = l.Note
		} else {
			l.Optional = true
			out = append(out, l)
		}
	}
	return out
}

// againModels are the choices of Generate image: the image's own request, then
// every model preset, by name.
func againModels(cfg *config.Config, img store.Image) []againModel {
	out := []againModel{{Label: img.PresetName + " (same)", Guidance: numPtr(img.GuidanceScale), Negative: img.NegativePrompt, LoRAs: loraRows(againLoRAs(cfg, img, ""))}}
	if img.Steps > 0 {
		out[0].Steps = strconv.Itoa(img.Steps)
	}
	for _, name := range cfg.PresetsFor(config.Image) {
		p := cfg.Presets[name]
		m := againModel{Name: name, Label: name, LoRAs: loraRows(againLoRAs(cfg, img, name))}
		if p.TakesGuidance() {
			m.Guidance, m.Negative = numPtr(p.GuidanceScale), p.NegativePrompt
		}
		if p.Steps > 0 {
			m.Steps = strconv.Itoa(p.Steps)
		}
		out = append(out, m)
	}
	return out
}

// Crops tells whether a redraw in this size cuts off edges, being of another shape.
func (d redrawDialog) Crops(size string) bool { return !gen.SameShape(size, d.Image.Size) }

func (s *Server) handleRedrawDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	if err == nil {
		err = s.againable(img)
	}
	if err != nil {
		fail(w, err)
		return
	}
	info, err := s.imageInfo(img)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	iw, ih, _ := strings.Cut(img.Size, "x")
	var sizes []string
	for _, size := range s.cfg().SizeList() {
		if size != img.Size {
			sizes = append(sizes, size)
		}
	}
	v.Dialog = redrawDialog{Image: img, Info: info, Guidance: numPtr(img.GuidanceScale), W: iw, H: ih, Sizes: sizes, Pick: r.URL.Query().Get("pick"), Edit: img.Origin == gen.Edit,
		Models: againModels(s.cfg(), img)}
	s.render(w, http.StatusOK, "redrawpanel", v)
}

// redrawSpecs reads the form of the panel "Make again": the images to make from img at
// the chosen size, one for each preset (or a row of variations for each).
func (s *Server) redrawSpecs(r *http.Request, img store.Image, vary string) ([]gen.Spec, error) {
	size, err := sizeFrom(r)
	if err != nil {
		return nil, err
	}
	if size == "" {
		size = img.Size
	}
	names := r.Form["preset"]
	if len(names) == 0 {
		return nil, errors.New("Tick at least one model.")
	}
	// A single ticket: one redraw, at the strength asked for. Variations: a row of sizes with the
	// image's seed, or of random seeds.
	specs := []gen.Spec{{Size: size}}
	if vary == "" {
		if t := r.Form.Get("strength"); t != "" {
			f, err := number(t)
			if err != nil || f < 0.1 || f > 1 {
				return nil, errors.New("The strength is a number from 0.1 to 1.")
			}
			specs[0].Strength = &f
		}
	} else {
		n, err := strconv.Atoi(r.Form.Get("vcount"))
		if err != nil || n < 2 || n > 20 {
			return nil, errors.New("Make 2 to 20 variations.")
		}
		specs = nil
		switch vary {
		case "size":
			step, err := strconv.Atoi(r.Form.Get("vstep"))
			if err != nil || step < 16 || step > 256 || step%16 != 0 {
				return nil, errors.New("The size step is 16 to 256 pixels, a multiple of 16.")
			}
			for _, sz := range gen.VariationSizes(size, n, step) {
				specs = append(specs, gen.Spec{Size: sz})
			}
		case "seed":
			for range n {
				seed := gen.RandomSeed()
				specs = append(specs, gen.Spec{Size: size, Seed: &seed})
			}
		default:
			return nil, errors.New("Unknown kind of variation.")
		}
	}
	var out []gen.Spec
	for i, name := range names {
		if slices.Contains(names[:i], name) {
			continue
		}
		if name != "" { // "" = the image's own settings
			if _, err := s.cfg().Preset(config.Image, name); err != nil {
				return nil, err
			}
		}
		for _, sp := range specs { // the same seeds for every model, to compare
			sp.Origin, sp.SourceImageID, sp.PresetName = gen.Redraw, img.ID, name
			out = append(out, sp)
		}
	}
	return out, nil
}

// generateSpecs reads the other half of the panel "Make again": the request of img from
// scratch once more, with the same seed or new ones, and other LoRAs or settings, or
// with another model preset.
func generateSpecs(r *http.Request, img store.Image, cfg *config.Config) ([]gen.Spec, error) {
	n, err := strconv.Atoi(r.Form.Get("rcount"))
	if err != nil || n < 1 || n > 50 {
		return nil, errors.New("Make 1 to 50 images.")
	}
	f := func(k string) string { return strings.TrimSpace(r.Form.Get(k)) }
	var set gen.Settings
	if set.Steps, err = parseSteps(f("steps")); err != nil {
		return nil, err
	}
	if set.GuidanceScale, err = parseGuidance(f("guidance")); err != nil {
		return nil, err
	}
	set.NegativePrompt = strings.ReplaceAll(f("negative"), "\r\n", "\n")
	name := r.Form.Get("rpreset")
	if name != "" {
		if img.Origin == gen.Edit {
			return nil, errors.New("An edit is made again only with its own model.")
		}
		if _, err := cfg.Preset(config.Image, name); err != nil {
			return nil, errors.New("There is no model preset " + name + " any more.")
		}
	}
	if set.GuidanceScale != nil || set.NegativePrompt != "" {
		if !gen.MadeBy(cfg, img.Model, img.PresetName, name).TakesGuidance() {
			return nil, gen.ErrNoGuidance
		}
	}
	settings := &set
	if name == "" && set.Steps == img.Steps && set.NegativePrompt == img.NegativePrompt && sameGuidance(set.GuidanceScale, img.GuidanceScale) {
		settings = nil
	}
	// The LoRAs ticked ("ron", by their place) with the strengths typed; none sent: as they are.
	rows := againLoRAs(cfg, img, name)
	if paths, scales := r.Form["rlora"], r.Form["rscale"]; len(paths) > 0 {
		if len(paths) != len(scales) || len(paths) != len(rows) {
			return nil, errors.New("The LoRAs changed meanwhile: open this again.")
		}
		for i, p := range paths {
			if p != rows[i].Path {
				return nil, errors.New("The LoRAs changed meanwhile: open this again.")
			}
			if r.Form.Has("ronset") {
				rows[i].Optional = !slices.Contains(r.Form["ron"], strconv.Itoa(i))
			}
			if rows[i].Optional {
				continue
			}
			if rows[i].Scale, err = number(scales[i]); err != nil {
				return nil, errors.New("A LoRA strength must be a number, such as 0.8.")
			}
		}
	}
	ls := config.Preset{LoRAs: rows}.Used()
	if len(ls) > config.MaxLoRAs {
		return nil, fmt.Errorf("At most %d LoRAs at once.", config.MaxLoRAs)
	}
	same := r.Form.Get("sameseed") != ""
	spread := 0.0
	if r.Form.Get("lstrength") != "" {
		if spread, err = number(r.Form.Get("lspread")); err != nil || spread < 0.001 || spread > 1 {
			return nil, errors.New("Change the strengths by 0.001 to 1.")
		}
	}
	shuffle := spread > 0
	if shuffle && len(ls) == 0 {
		return nil, errors.New("There are no LoRAs to change.")
	}
	switch {
	case same && !shuffle && settings == nil && name == "" && slices.Equal(ls, imageLoRAs(img)):
		return nil, errors.New("With the same seed, change something, or it is the same picture again.")
	case same && !shuffle && n > 1:
		return nil, errors.New("With the same seed and LoRAs, every try gives the same picture: make one, or untick Same seed.")
	}
	asIs := name == "" && slices.Equal(ls, imageLoRAs(img))
	if asIs {
		ls = nil // the image's own
	}
	loras := make([][]config.LoRA, n)
	for i := range loras {
		loras[i] = ls
	}
	if shuffle {
		if ls == nil {
			ls = imageLoRAs(img)
		}
		loras = gen.ShuffleLoRAs(ls, n, spread)
	}
	var out []gen.Spec
	for _, ls := range loras {
		sp := gen.Spec{Origin: gen.Regenerate, SourceImageID: img.ID, LoRAs: ls, NoLoRAs: !asIs && len(ls) == 0, Settings: settings, PresetName: name}
		if !same {
			seed := gen.RandomSeed()
			sp.Seed = &seed
		}
		out = append(out, sp)
	}
	return out, nil
}

func sameGuidance(a, b *float64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// handleImageAgain queues what the panel "Make again" asks for: image-to-image from the
// stored PNG, with the image's own settings or other configs, or its request again (Generate image).
func (s *Server) handleImageAgain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	img, err := s.st.Image(id)
	if err == nil {
		if r.Form.Get("how") == "regenerate" {
			err = s.againable(img)
		} else {
			err = redrawable(img)
		}
	}
	if err != nil {
		fail(w, err)
		return
	}
	var specs []gen.Spec
	if r.Form.Get("how") == "regenerate" {
		specs, err = generateSpecs(r, img, s.cfg())
	} else {
		specs, err = s.redrawSpecs(r, img, r.Form.Get("vary"))
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var jobs []store.NewJob
	for _, sp := range specs {
		jobs = append(jobs, store.NewJob{PromptID: img.PromptID, Params: sp})
	}
	lane := store.LaneBackground
	if r.PostForm.Get("asap") != "" {
		lane = store.LanePriority
	}
	if _, err := s.st.Enqueue(lane, jobs); err != nil {
		serverError(w, err)
		return
	}
	s.queued(w, len(jobs), config.Image, lane)
	w.WriteHeader(http.StatusNoContent) // the panel stays, for more
}

// estimate is what one kind of variation in the panel "Make again" promises.
type estimate struct{ ID, Text string }

// handleRedrawEstimate answers the panel "Make again" as it is filled in: how many
// images each kind of variation makes and how long that took before.
func (s *Server) handleRedrawEstimate(w http.ResponseWriter, r *http.Request) {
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
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	// The numbers of a kind not chosen are not sent.
	if r.Form.Get("vcount") == "" {
		r.Form.Set("vcount", "5")
	}
	if r.Form.Get("vstep") == "" {
		r.Form.Set("vstep", "32")
	}
	earlier := map[string][]store.Timing{}
	half := map[string]bool{} // only whole images known: a redraw runs half the steps
	var out []estimate
	for _, vary := range []string{"", "size", "seed"} {
		e := estimate{ID: "est-" + vary}
		specs, err := s.redrawSpecs(r, img, vary)
		if err != nil { // being filled in: say nothing
			out = append(out, e)
			continue
		}
		var total time.Duration
		known := true
		for _, sp := range specs {
			ts, ok := earlier[sp.PresetName]
			if !ok {
				model, steps, guidance := img.Model, img.Steps, img.GuidanceScale
				if p, ok := s.cfg().Presets[sp.PresetName]; ok && sp.PresetName != "" {
					model, steps, guidance = p.Model, p.Steps, p.GuidanceScale
				}
				if ts, err = s.st.Timings(model, steps, guidance, true); err == nil && len(ts) == 0 {
					half[sp.PresetName] = true
					ts, err = s.st.Timings(model, steps, guidance, false)
				}
				if err != nil {
					serverError(w, err)
					return
				}
				earlier[sp.PresetName] = ts
			}
			d, ok := gen.Estimate(ts, sp.Size)
			if half[sp.PresetName] {
				strength := gen.DefaultStrength
				if sp.Strength != nil {
					strength = *sp.Strength
				}
				d = time.Duration(float64(d) * strength)
			}
			known = known && ok
			total += d
		}
		e.Text = promise(len(specs), total, known)
		out = append(out, e)
	}
	{ // from scratch, all the steps, unless it was a redraw itself
		e := estimate{ID: "est-lora"}
		if specs, err := generateSpecs(r, img, s.cfg()); err != nil {
			if r.Form.Get("how") == "regenerate" {
				e.Text = err.Error()
			}
		} else {
			model, steps, guidance := img.Model, img.Steps, img.GuidanceScale
			if o := specs[0].Settings; o != nil {
				steps, guidance = o.Steps, o.GuidanceScale
			}
			if p, err := s.cfg().Preset(config.Image, specs[0].PresetName); err == nil && specs[0].PresetName != "" {
				model = p.Model
			}
			ts, err := s.st.Timings(model, steps, guidance, img.Origin == gen.Redraw)
			if err != nil {
				serverError(w, err)
				return
			}
			d, known := gen.Estimate(ts, img.Size)
			e.Text = promise(len(specs), time.Duration(len(specs))*d, known)
		}
		out = append(out, e)
	}
	v := s.baseView(r)
	v.Dialog = out
	s.render(w, http.StatusOK, "estimates", v)
}

// promise words how many images there will be and how long they take.
func promise(n int, d time.Duration, known bool) string {
	s := "1 image"
	if n != 1 {
		s = strconv.Itoa(n) + " images"
	}
	if known {
		return s + " in " + roughly(d)
	}
	return s + ", no idea yet how long"
}

// roughly words a duration without false precision.
func roughly(d time.Duration) string {
	switch s := d.Seconds(); {
	case s < 2:
		return "about a second"
	case s < 20:
		return fmt.Sprintf("about %.0f seconds", s)
	case s < 90:
		return fmt.Sprintf("about %.0f seconds", math.Round(s/5)*5)
	case s < 90*60:
		return fmt.Sprintf("about %.0f minutes", math.Round(s/60))
	default:
		return fmt.Sprintf("about %.1f hours", s/3600)
	}
}
