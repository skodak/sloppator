package webui

import (
	_ "embed"
	"html/template"
	"net/http"
	"path"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

// advHelpText explains the settings above Generate: "# " and the label of a field, then what is for
// every model, then "## " and a family for what is only for it.
//
//go:embed advhelp.md
var advHelpText string

// advHelpTopics are the topics of advHelpText: by label, the text for all and by family.
var advHelpTopics = parseAdvHelp(advHelpText)

type advHelpTopic struct {
	all      string
	families map[string]string
}

func parseAdvHelp(text string) map[string]*advHelpTopic {
	out := map[string]*advHelpTopic{}
	var t *advHelpTopic
	family := ""
	for _, line := range strings.SplitAfter(text, "\n") {
		switch {
		case strings.HasPrefix(line, "# "):
			t, family = &advHelpTopic{families: map[string]string{}}, ""
			out[strings.TrimSpace(line[2:])] = t
		case t == nil: // the comment on top
		case strings.HasPrefix(line, "## "):
			family = strings.TrimSpace(line[3:])
		case family != "":
			t.families[family] += line
		default:
			t.all += line
		}
	}
	return out
}

// advHelp is the side panel with the help of the settings above Generate, for one model preset.
type advHelp struct {
	PromptID                  int64
	Chosen                    string // "preset" as asked: "" = the inherited one
	PresetName, Model, Family string
	Topics                    []helpTopic
	LoRAs                     []loraHelp
	Offline                   bool // the server's list of LoRAs is not known now
}

type helpTopic struct {
	Title string
	Text  []template.HTML
}

// loraHelp is one LoRA of the preset, with what the server tells of it.
type loraHelp struct {
	Path, Name, Scale, Note string
	Optional                bool
	Recommended, Range      string // "" = not told
	Triggers                []string
	Fit                     string // "yes", "no" or "" for not known
	Focus                   bool   // its mark was clicked
}

// advFields are the labels of the settings above Generate, as promptbar.html shows them.
// The first is how a model makes anything at all, for beginners.
func advFields(p store.Prompt, preset config.Preset) []string {
	out := []string{"How it works"}
	if !p.Video() && !(p.Audio() && gen.Limits(preset).NoSteps) {
		out = append(out, "Steps")
	}
	if !p.Video() && !p.Audio() {
		if preset.TakesGuidance() {
			out = append(out, "Guidance", "Negative prompt")
		}
		if preset.CondLayers() > 0 {
			out = append(out, "Global gain", "Layer weights")
		}
	}
	if p.Video() {
		if gen.HasModes(preset) {
			out = append(out, "Mode")
		} else if gen.TakesPictures(preset) {
			out = append(out, "Source images")
		}
	}
	if preset.HasLanguage() {
		out = append(out, "Language of the lyrics")
	}
	if len(preset.LoRAs) > 0 {
		out = append(out, "LoRAs")
	}
	return out
}

// handleAdvHelp opens the help of the settings above Generate in the side panel. The model preset is
// the one chosen there ("preset", "" for the inherited one), as it may not be saved yet.
func (s *Server) handleAdvHelp(w http.ResponseWriter, r *http.Request) {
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
	q := r.URL.Query()
	name := q.Get("preset")
	if name == "" {
		if q.Has("preset") {
			p.PresetName.Valid = false
		}
		if name, err = s.effectivePreset(p); err != nil {
			serverError(w, err)
			return
		}
	}
	preset, err := s.cfg().Preset(p.Media, name)
	if err != nil {
		fail(w, err)
		return
	}
	d := advHelp{PromptID: p.ID, Chosen: q.Get("preset"), PresetName: name, Model: preset.Model}
	family := preset.WorksLike()
	for _, f := range config.Families {
		if f.ID == family {
			d.Family = f.Name
		}
	}
	for _, label := range advFields(p, preset) {
		t, h := advHelpTopics[label], helpTopic{Title: label}
		if t == nil { // TestAdvHelpText finds it
			t = &advHelpTopic{}
		}
		for _, text := range []string{t.all, t.families[family]} {
			if strings.TrimSpace(text) != "" {
				h.Text = append(h.Text, markdown(text))
			}
		}
		d.Topics = append(d.Topics, h)
	}
	info, _, at := s.lastInfo()
	d.Offline = at.IsZero()
	for _, l := range preset.LoRAs {
		h := loraHelp{Path: l.Path, Name: strings.TrimSuffix(path.Base(l.Path), ".safetensors"), Scale: num(l.Scale), Note: l.Note,
			Optional: l.Optional, Focus: l.Path == q.Get("lora")}
		for _, x := range info.LoRAs {
			if x.ID != l.Path {
				continue
			}
			o := optionOf(x, preset.Model)
			h.Recommended, h.Fit, h.Triggers = o.Scale, o.Fit, x.Triggers
			if x.Range != nil {
				h.Range = num(x.Range[0]) + " to " + num(x.Range[1])
			}
		}
		d.LoRAs = append(d.LoRAs, h)
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "advhelp", v)
}

// LoRAHelps tells whether the help has more of a LoRA than its row: a note or trigger words.
func (v view) LoRAHelps(l config.LoRA) bool {
	if strings.TrimSpace(l.Note) != "" {
		return true
	}
	for _, x := range v.serverLoRAs {
		if x.ID == l.Path && len(x.Triggers) > 0 {
			return true
		}
	}
	return false
}
