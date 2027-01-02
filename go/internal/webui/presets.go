package webui

// The model presets of Settings ("presets" in config.json): the page of one, adding,
// changing and deleting them.

import (
	"errors"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/setup"
	"github.com/skodak/sloppator/go/internal/store"
)

const maxNote = 500 // characters

type loraRow struct {
	Path, Scale, Note string
	Optional          bool
}

// presetForm is a model preset as typed.
type presetForm struct {
	Old                       string // its name before; "" = a new one
	Name, Model, Family       string
	Guess                     bool // another model was chosen in the form: its family comes along
	Models                    []modelOption
	Steps, Guidance, Negative string
	Gain, Weights             string // of the conditioning, for models with CondLayers
	Mode                      string // of a video, one of config.VideoModes
	Detail                    string // of the source images of a video
	Language                  string // of the lyrics of music
	Color                     string
	LoRAs                     []loraRow
	Suggest                   []loraOption // for the fields of its LoRAs
	Others                    []loraOption // those the server says are not for its model: not suggested
	Default                   bool
	Video                     bool   // no settings but the mode or detail, and LoRAs: the models have their own
	Audio                     bool   // only steps
	Title                     string // what kind of model preset, over its page
	media                     string // likewise, as in the config; it stays when the form is saved
	Error                     string
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// nums are numbers as typed in a field: "1, 0.8, 1".
func nums(fs []float64) string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = num(f)
	}
	return strings.Join(out, ", ")
}

func formOf(p config.Preset) presetForm {
	d := presetForm{media: p.Media, Model: p.Model, Family: p.WorksLike(), Negative: p.NegativePrompt, Mode: p.VideoMode(), Detail: p.Detail, Language: p.Language, Color: p.Color}
	if p.Steps > 0 {
		d.Steps = strconv.Itoa(p.Steps)
	}
	if p.GuidanceScale != nil {
		d.Guidance = num(*p.GuidanceScale)
	}
	if p.CondGain != nil {
		d.Gain = num(*p.CondGain)
	}
	d.Weights = nums(p.CondWeights)
	for _, l := range p.LoRAs {
		d.LoRAs = append(d.LoRAs, loraRow{l.Path, num(l.Scale), l.Note, l.Optional})
	}
	return d
}

// Kind is what the form says of the model.
func (d presetForm) Kind() config.Preset {
	return config.Preset{Media: d.media, Model: d.Model, Family: d.Family}
}

// Families are those to choose from.
func (d presetForm) Families() (out []config.Family) {
	for _, f := range config.Families {
		if f.Media == d.Kind().Makes() {
			out = append(out, f)
		}
	}
	return out
}

func (d *presetForm) fill(c *config.Config, info mlx.Info, online bool) {
	makes, kind := c.Presets[d.Old].Makes(), mlx.KindImage
	switch makes {
	case config.Image:
	case config.Video:
		kind = mlx.KindVideo
	case config.Audio:
		kind = mlx.KindSound
	case config.Music:
		kind = mlx.KindMusic
	case config.Speech:
		kind = mlx.KindSpeech
	default:
		kind = mlx.KindOther
	}
	d.Video, d.Audio = makes == config.Video, store.Image{Media: makes}.Audio()
	d.Models = modelOptions(info.Of(kind), d.Model, online)
	d.Default = d.Old != "" && d.Old == c.DefaultName(makes)
	d.Title = "Model preset"
	for _, k := range presetKinds {
		if k.media == makes {
			d.Title = strings.TrimSuffix(k.title, "s")
		}
	}
	d.Suggest, d.Others = loraOptions(c, info.LoRAs, d.Model, d.Old)
}

// loraOption is a LoRA the server names or another model preset has, as suggested for a
// field, with what is known about it.
type loraOption struct {
	ID       string
	In       string // the other model presets of this model that have it
	Use      string // the strength it has there
	Note     string // its note there, else the trigger words the server tells
	Scale    string // recommended strength; "" = not said
	Hint     string // its range and trigger words, in words
	Fit      string // "yes", "no" or "" for not known
	Triggers string
}

func optionOf(l mlx.LoRA, model string) loraOption {
	o := loraOption{ID: l.ID, Triggers: strings.Join(l.Triggers, ", ")}
	if l.Scale != nil {
		o.Scale = num(*l.Scale)
	}
	var hint []string
	if r := l.Range; r != nil {
		hint = append(hint, "works from "+num(r[0])+" to "+num(r[1]))
	}
	if o.Triggers != "" {
		hint = append(hint, "trigger words: "+o.Triggers)
		o.Note = "Trigger words: " + o.Triggers
	}
	o.Hint = strings.Join(hint, "; ")
	if model != "" {
		if fits, ok := l.Fits(model); ok && fits {
			o.Fit = "yes"
		} else if ok {
			o.Fit = "no"
		}
	}
	return o
}

// loraOptions are the LoRAs to suggest in the model preset old: first those that other
// presets of the same model have, so that a path is typed only once, then those the server
// says fit it, then those it says nothing about; by name within each. The others do not fit.
func loraOptions(c *config.Config, ls []mlx.LoRA, model, old string) (out, others []loraOption) {
	mine := map[string]loraOption{}
	for _, name := range usedBy(c, model) {
		if name == old {
			continue
		}
		for _, l := range c.Presets[name].LoRAs {
			o, ok := mine[l.Path]
			if !ok {
				o = loraOption{ID: l.Path, In: name, Use: num(l.Scale)}
			} else if !slices.Contains(strings.Split(o.In, ", "), name) {
				o.In += ", " + name
			}
			if o.Note == "" {
				o.Note = l.Note
			}
			mine[l.Path] = o
		}
	}
	var fit, open []loraOption
	for _, l := range ls {
		o := optionOf(l, model)
		if m, ok := mine[l.ID]; ok {
			o.In, o.Use = m.In, m.Use
			if m.Note != "" {
				o.Note = m.Note
			}
			mine[l.ID] = o
			continue
		}
		switch o.Fit {
		case "yes":
			fit = append(fit, o)
		case "no":
			others = append(others, o)
		default:
			open = append(open, o)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(mine)) {
		out = append(out, mine[path])
	}
	return append(append(out, fit...), open...), others
}

// serverLoRA is a LoRA of the server's list on its page.
type serverLoRA struct {
	loraOption
	For  string     // the models it fits, in words
	Used []usedLink // the model presets that use it
}

// loraUsedBy names the model presets that use a LoRA.
func loraUsedBy(c *config.Config, id string) []string {
	var names []string
	for name, p := range c.Presets {
		if slices.ContainsFunc(p.LoRAs, func(l config.LoRA) bool { return l.Path == id }) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// advance puts in what the settings beside Generate change.
func (d *presetForm) advance(q url.Values) {
	for k, to := range map[string]*string{"steps": &d.Steps, "guidance": &d.Guidance, "gain": &d.Gain, "weights": &d.Weights, "negative": &d.Negative, "mode": &d.Mode, "detail": &d.Detail, "language": &d.Language} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			*to = v
		}
	}
	for i, path := range q["lora"] {
		for j := range d.LoRAs {
			if d.LoRAs[j].Path == path && i < len(q["scale"]) && strings.TrimSpace(q["scale"][i]) != "" {
				d.LoRAs[j].Scale = q["scale"][i]
			}
			if d.LoRAs[j].Path == path && q.Has("lonset") {
				d.LoRAs[j].Optional = !slices.Contains(q["lon"], path)
			}
		}
	}
}

type serverModel struct {
	ID, Label string
	Name      string     // for people, "" when not known
	Types     string     // what else it is for
	Used      []usedLink // the model presets that use it
}

type usedLink struct {
	Name string
	URL  template.URL
}

// newPresetDialog asks for the name of a copy, or of one more for a model in use.
type newPresetDialog struct {
	Model, Copy string
	Name        string
	Carry       []struct{ Key, Value string } // the settings beside Generate, to be sent along
	Error       string
}

func (s *Server) handlePresetNewDialog(w http.ResponseWriter, r *http.Request) {
	s.renderPresetNew(w, r, newPresetDialog{Copy: r.URL.Query().Get("copy")}, r.URL.Query())
}

func (s *Server) renderPresetNew(w http.ResponseWriter, r *http.Request, d newPresetDialog, q url.Values) {
	c := s.cfg()
	switch {
	case d.Copy != "":
		if _, ok := c.Presets[d.Copy]; !ok {
			fail(w, fmt.Errorf("%s is not there any more", d.Copy))
			return
		}
		if d.Name == "" {
			d.Name = setup.Free(d.Copy+" copy", c.Presets)
		}
		for _, k := range []string{"size", "custom", "steps", "guidance", "gain", "weights", "negative", "mode", "detail", "lora", "scale", "lonset", "lon"} {
			for _, v := range q[k] {
				d.Carry = append(d.Carry, struct{ Key, Value string }{k, strings.TrimSpace(v)})
			}
		}
	case d.Model != "":
		if d.Name == "" {
			d.Name = setup.Name(d.Model, c.Presets)
		}
	default:
		fail(w, errors.New("which model?"))
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "presetnewdialog", v)
}

func usedBy(c *config.Config, model string) []string {
	var names []string
	for name, p := range c.Presets {
		if p.Model == model {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// makes tells what a new model preset of the model is for, as the config wants it: "" for images.
func (s *Server) makes(model string) string {
	info, _, _ := s.lastInfo()
	for _, m := range info.Models {
		switch {
		case m.ID != model:
		case m.Kind == mlx.KindVideo:
			return config.Video
		case m.Kind == mlx.KindSound:
			return config.Audio
		case m.Kind == mlx.KindMusic:
			return config.Music
		case m.Kind == mlx.KindSpeech:
			return config.Speech
		}
	}
	return ""
}

// handlePresetNew adds one and opens its page; from under the editor it only
// joins the list there. The name is asked only for a copy, or when the
// model is in use already.
func (s *Server) handlePresetNew(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	c := s.cfg()
	d := newPresetDialog{Model: strings.TrimSpace(r.PostForm.Get("model")), Copy: r.PostForm.Get("copy"), Name: strings.TrimSpace(r.PostForm.Get("name"))}
	f := presetForm{Model: d.Model, media: s.makes(d.Model)}
	if d.Copy != "" {
		p, ok := c.Presets[d.Copy]
		if !ok {
			fail(w, fmt.Errorf("%s is not there any more", d.Copy))
			return
		}
		f = formOf(p)
		f.advance(r.PostForm)
	} else if !r.PostForm.Has("name") && d.Model != "" {
		if len(usedBy(c, d.Model)) > 0 {
			s.renderPresetNew(w, r, d, nil)
			return
		}
		d.Name = setup.Name(d.Model, c.Presets)
	}
	f.Name = d.Name
	p, err := f.preset()
	if err == nil {
		err = s.saveConfig(func(c *config.Config) (*config.Config, error) {
			return c.Update(func(n *config.Config) error { return putPreset(n, "", f.Name, p) })
		})
	}
	if err != nil {
		d.Error = capitalize(err.Error()) + "."
		s.renderPresetNew(w, r, d, r.PostForm)
		return
	}
	v, err := s.fullView(r)
	if err != nil {
		serverError(w, err)
		return
	}
	if v.Prompt == nil {
		navigate(w, sel{Settings: setPreset, Preset: f.Name})
		return
	}
	if r.PostForm.Has("size") { // as it is chosen there
		v.setSize(r.PostForm.Get("size"), r.PostForm.Get("custom"))
	}
	v.RunOOB = true
	w.Header().Set("HX-Trigger-After-Settle", headerJSON(map[string]any{"mig:dlgclose": nil,
		"mig:toast": map[string]string{"text": "Saved as " + f.Name + ". Choose it in the list of model presets."}}))
	s.render(w, http.StatusOK, "runcfgadv", v)
}

func (s *Server) handleLoRARow(w http.ResponseWriter, r *http.Request) {
	v := s.baseView(r)
	v.Dialog = loraRow{Scale: "1"}
	s.render(w, http.StatusOK, "lorarow", v)
}

// handleLoRANames suggests LoRAs for the model just chosen in the form of a preset.
func (s *Server) handleLoRANames(w http.ResponseWriter, r *http.Request) {
	v := s.baseView(r)
	info, _, _ := s.lastInfo()
	d := presetForm{Model: r.FormValue("model"), Old: r.FormValue("old"), Guess: true}
	d.media = s.cfg().Presets[d.Old].Media
	d.Suggest, d.Others = loraOptions(s.cfg(), info.LoRAs, d.Model, d.Old)
	v.Set = &settingsView{Preset: d}
	s.render(w, http.StatusOK, "setmodelparts", v)
}

// number reads a decimal typed with a point or a comma.
func number(s string) (float64, error) {
	f, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
	if err != nil || f != f || f > 1000 || f < -1000 {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	return f, nil
}

func parseSteps(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 200 {
		return 0, errors.New("steps must be a number from 1 to 200, or empty")
	}
	return n, nil
}

func parseMode(s string) (string, error) {
	if !slices.ContainsFunc(config.VideoModes, func(m config.VideoMode) bool { return m.ID == s }) {
		return "", fmt.Errorf("unknown mode %q", s)
	}
	return s, nil
}

func parseDetail(s string) (string, error) {
	if s != config.DetailMatch && s != config.DetailMax {
		return "", fmt.Errorf("unknown detail %q", s)
	}
	return s, nil
}

func parseGuidance(s string) (*float64, error) {
	if s == "" {
		return nil, nil
	}
	g, err := number(s)
	if err != nil || g < 0 {
		return nil, errors.New("guidance must be a number, or empty")
	}
	return &g, nil
}

// parseGain reads the global gain of the conditioning; "" = the model's own.
func parseGain(s string) (*float64, error) {
	if s == "" {
		return nil, nil
	}
	g, err := number(s)
	if err != nil || g < 0 || g > 10 {
		return nil, errors.New("the global gain must be a number from 0 to 10, or empty")
	}
	return &g, nil
}

// parseWeights reads the layer weights of the conditioning, n of them (any number for 0); "" = the model's own.
func parseWeights(s string, n int) ([]float64, error) {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	if len(fields) == 0 {
		return nil, nil
	}
	if n > 0 && len(fields) != n {
		return nil, fmt.Errorf("layer weights: this model takes %d numbers, not %d", n, len(fields))
	}
	out := make([]float64, len(fields))
	for i, f := range fields {
		w, err := number(f)
		if err != nil {
			return nil, fmt.Errorf("layer weights: %q is not a number", f)
		}
		out[i] = w
	}
	return out, nil
}

func parseTemperature(s string) (*float64, error) {
	if s == "" {
		return nil, nil
	}
	t, err := number(s)
	if err != nil || t < 0 || t > 2 {
		return nil, errors.New("temperature must be a number from 0 to 2, or empty")
	}
	return &t, nil
}

// preset reads the form; rows without a path are dropped.
func (d presetForm) preset() (config.Preset, error) {
	p := config.Preset{Media: d.media, Model: d.Model, NegativePrompt: d.Negative, Color: d.Color}
	if err := config.CheckName(d.Name); err != nil {
		return p, err
	}
	if d.Color != "" && !slices.Contains(config.Colors, d.Color) {
		return p, errors.New("unknown colour")
	}
	if d.Model == "" {
		return p, errors.New("choose a model")
	}
	if d.Family != "" && !config.IsFamily(p.Makes(), d.Family) {
		return p, errors.New("unknown family")
	}
	if d.Family != p.WorksLike() { // else only guessed, which a release can do better
		p.Family = d.Family
	}
	var err error
	if p.Steps, err = parseSteps(d.Steps); err != nil {
		return p, err
	}
	if p.GuidanceScale, err = parseGuidance(d.Guidance); err != nil {
		return p, err
	}
	// Kept also for a model without them, as the mode is, for when it is one with them again.
	if p.CondGain, err = parseGain(d.Gain); err != nil {
		return p, err
	}
	if p.CondWeights, err = parseWeights(d.Weights, p.CondLayers()); err != nil {
		return p, err
	}
	if d.Mode != "" && d.Mode != config.OneStage && d.media == config.Video {
		if p.Mode, err = parseMode(d.Mode); err != nil {
			return p, err
		}
	}
	if d.Language != "" && d.Language != config.Languages[0].ID && d.media == config.Music {
		if !slices.ContainsFunc(config.Languages, func(l config.Language) bool { return l.ID == d.Language }) {
			return p, errors.New("unknown language")
		}
		p.Language = d.Language
	}
	if d.Detail != "" && d.Detail != config.DetailMatch && d.media == config.Video {
		if p.Detail, err = parseDetail(d.Detail); err != nil {
			return p, err
		}
	}
	for _, l := range d.LoRAs {
		path, err := config.CleanLoRA(l.Path)
		if err != nil {
			return p, err
		}
		scale := 1.0
		if strings.TrimSpace(l.Scale) != "" {
			if scale, err = number(l.Scale); err != nil {
				return p, fmt.Errorf("strength of the LoRA: %w", err)
			}
		}
		note := strings.TrimSpace(l.Note)
		if utf8.RuneCountInString(note) > maxNote {
			return p, fmt.Errorf("the note of a LoRA can have at most %d characters", maxNote)
		}
		if slices.ContainsFunc(p.LoRAs, func(x config.LoRA) bool { return x.Path == path }) {
			return p, fmt.Errorf("the LoRA %s is there twice", path)
		}
		p.LoRAs = append(p.LoRAs, config.LoRA{Path: path, Scale: scale, Optional: l.Optional, Note: note})
	}
	if len(p.Used()) > config.MaxLoRAs {
		return p, fmt.Errorf("at most %d LoRAs can be on, make the others optional", config.MaxLoRAs)
	}
	return p, nil
}

func (s *Server) handlePresetSave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	f := func(k string) string { return strings.TrimSpace(r.PostForm.Get(k)) }
	d := presetForm{Old: r.PostForm.Get("old"), Name: f("name"), Model: f("model"), Family: f("family"), Steps: f("steps"), Guidance: f("guidance"), Negative: f("negative"), Gain: f("gain"), Weights: f("weights"), Mode: f("mode"), Detail: f("detail"), Language: f("language"), Color: f("color")}
	d.media = s.cfg().Presets[d.Old].Media
	if !r.PostForm.Has("mode") { // not offered for its model: kept for when it is one that has them
		d.Mode = s.cfg().Presets[d.Old].Mode
	}
	if !r.PostForm.Has("gain") {
		old := formOf(s.cfg().Presets[d.Old])
		d.Gain, d.Weights = old.Gain, old.Weights
	}
	if !r.PostForm.Has("language") {
		d.Language = s.cfg().Presets[d.Old].Language
	}
	if !r.PostForm.Has("detail") {
		d.Detail = s.cfg().Presets[d.Old].Detail
	}
	paths, scales := r.PostForm["lora"], r.PostForm["scale"]
	for i, p := range paths {
		if strings.TrimSpace(p) != "" && i < len(scales) {
			l := loraRow{Path: p, Scale: scales[i]}
			if use, notes := r.PostForm["luse"], r.PostForm["note"]; i < len(use) && i < len(notes) {
				l.Optional, l.Note = use[i] == "optional", notes[i]
			}
			d.LoRAs = append(d.LoRAs, l)
		}
	}
	p, err := d.preset()
	if err == nil && d.Old == "" {
		err = errors.New("which model preset?")
	}
	if err == nil {
		// File first: a rename that fails after it leaves names without a
		// model, which the page shows, and nothing lost.
		err = s.saveConfig(func(c *config.Config) (*config.Config, error) {
			n, err := c.Update(func(n *config.Config) error { return putPreset(n, d.Old, d.Name, p) })
			if err == nil && d.Old != "" && d.Old != d.Name {
				err = s.st.RenamePreset(d.Old, d.Name)
			}
			return n, err
		})
	}
	if err != nil { // what was typed stays
		v := s.baseView(r)
		v.Sel = sel{Settings: setPreset, Preset: d.Old}
		s.settingsView(&v)
		v.Set.Checking = false
		if v.Sel.Settings == setPreset {
			d.Error = capitalize(err.Error()) + "."
			info, why, at := s.lastInfo()
			d.fill(s.cfg(), info, why == "" && !at.IsZero())
			v.Set.Preset = d
		} else {
			v.Set.Error = capitalize(err.Error()) + "."
		}
		v.OOB = true
		s.render(w, http.StatusOK, "setanswer", v)
		return
	}
	s.settle()
	at := sel{Settings: setPreset, Preset: d.Name}
	w.Header().Set("HX-Replace-Url", at.URL())
	say(w, "Saved.")
	s.showSettings(w, r, at, "", "")
}

// putPreset adds or replaces one, perhaps under a new name.
func putPreset(n *config.Config, old, name string, p config.Preset) error {
	if _, ok := n.Presets[old]; old != "" && !ok {
		return fmt.Errorf("%s is not there any more", old)
	}
	for other := range n.Presets {
		if other != old && strings.EqualFold(other, name) {
			return fmt.Errorf("there is a model preset named %s already", other)
		}
	}
	def := n.DefaultName(p.Makes())
	if len(n.PresetsFor(p.Makes())) == 0 {
		def = name
	}
	if n.Presets == nil {
		n.Presets = map[string]config.Preset{}
	}
	if old != "" && old == def {
		def = name
	}
	delete(n.Presets, old)
	n.Presets[name] = p
	n.SetDefault(p.Makes(), def)
	return nil
}

type presetDeleteDialog struct {
	Name                     string
	Folders, Prompts, Queued int
	Error                    string
}

func (s *Server) handlePresetDeleteDialog(w http.ResponseWriter, r *http.Request) {
	s.renderPresetDelete(w, r, presetDeleteDialog{Name: r.URL.Query().Get("name")})
}

func (s *Server) renderPresetDelete(w http.ResponseWriter, r *http.Request, d presetDeleteDialog) {
	var err error
	if d.Folders, d.Prompts, d.Queued, err = s.st.PresetUse(d.Name); err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "presetdeletedialog", v)
}

func (s *Server) handlePresetDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		if _, _, queued, err := s.st.PresetUse(name); err != nil {
			return nil, err
		} else if queued > 0 {
			return nil, fmt.Errorf("images are waiting for %s: let them finish or cancel them first", name)
		}
		n, err := c.Update(func(n *config.Config) error {
			makes := n.Presets[name].Makes()
			def := n.DefaultName(makes)
			if name == def {
				return errors.New("this is the default: make another one the default first")
			}
			n.SetDefault(makes, def)
			delete(n.Presets, name)
			return nil
		})
		if err != nil {
			return nil, err
		}
		return n, s.st.RenamePreset(name, "")
	})
	if err != nil {
		s.renderPresetDelete(w, r, presetDeleteDialog{Name: name, Error: capitalize(err.Error()) + "."})
		return
	}
	s.settle()
	navigate(w, sel{Settings: setServer})
}
