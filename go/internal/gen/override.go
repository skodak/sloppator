package gen

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
)

// Override is what the settings beside Generate change in a preset, for some images only. Zero
// values leave the preset's own.
type Override struct {
	Steps          int      `json:"steps,omitempty"`
	GuidanceScale  *float64 `json:"guidance_scale,omitempty"`
	NegativePrompt string   `json:"negative_prompt,omitempty"`
	Mode           string   `json:"mode,omitempty"` // of a video; also OneStage is said
	Detail         string   `json:"reference_detail,omitempty"`
	Language       string   `json:"language,omitempty"` // of lyrics
	// LoRAs are other strengths for LoRAs of the preset, found by their path.
	LoRAs []config.LoRA `json:"loras,omitempty"`
	// On are optional LoRAs of the preset to use, Off others to leave out, by their paths.
	On  []string `json:"loras_on,omitempty"`
	Off []string `json:"loras_off,omitempty"`
}

// Empty tells that it changes nothing.
func (o *Override) Empty() bool {
	return o == nil || o.Steps == 0 && o.GuidanceScale == nil && o.NegativePrompt == "" && o.Mode == "" && o.Detail == "" && o.Language == "" && len(o.LoRAs) == 0 && len(o.On) == 0 && len(o.Off) == 0
}

// Apply returns p with the changes; p itself stays as it is.
func (o *Override) Apply(p config.Preset) (config.Preset, error) {
	if o.Empty() {
		return p, nil
	}
	if o.Steps != 0 {
		p.Steps = o.Steps
	}
	if o.GuidanceScale != nil {
		p.GuidanceScale = o.GuidanceScale
	}
	if o.NegativePrompt != "" {
		p.NegativePrompt = o.NegativePrompt
	}
	if o.Mode != "" {
		p.Mode = o.Mode
	}
	if o.Detail != "" {
		p.Detail = o.Detail
	}
	if o.Language != "" {
		p.Language = o.Language
	}
	p.LoRAs = slices.Clone(p.LoRAs)
	for _, l := range o.LoRAs {
		i := slices.IndexFunc(p.LoRAs, func(x config.LoRA) bool { return x.Path == l.Path })
		if i < 0 {
			return p, fmt.Errorf("the model preset has no LoRA %s any more", l.Path)
		}
		p.LoRAs[i].Scale = l.Scale
	}
	for _, on := range o.On {
		if !slices.ContainsFunc(p.LoRAs, func(x config.LoRA) bool { return x.Path == on }) {
			return p, fmt.Errorf("the model preset has no LoRA %s any more", on)
		}
	}
	for i := range p.LoRAs { // one to leave out may be gone from the preset: just as well
		l := &p.LoRAs[i]
		l.Optional = (l.Optional || slices.Contains(o.Off, l.Path)) && !slices.Contains(o.On, l.Path)
	}
	if len(p.Used()) > config.MaxLoRAs {
		return p, fmt.Errorf("at most %d LoRAs at once", config.MaxLoRAs)
	}
	return p, nil
}

func (o *Override) String() string {
	if o.Empty() {
		return ""
	}
	num := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	var out []string
	if o.Mode != "" {
		out = append(out, config.ModeName(o.Mode))
	}
	if o.Detail != "" {
		out = append(out, strings.ToLower(config.DetailName(o.Detail)))
	}
	if o.Language != "" {
		out = append(out, config.LanguageName(o.Language))
	}
	if o.Steps != 0 {
		out = append(out, strconv.Itoa(o.Steps)+" steps")
	}
	if o.GuidanceScale != nil {
		out = append(out, "cfg "+num(*o.GuidanceScale))
	}
	if o.NegativePrompt != "" {
		out = append(out, "negative prompt")
	}
	for _, l := range o.LoRAs {
		out = append(out, "LoRA ×"+num(l.Scale))
	}
	for _, p := range o.On {
		out = append(out, "with "+loraName(p))
	}
	for _, p := range o.Off {
		out = append(out, "without "+loraName(p))
	}
	return strings.Join(out, ", ")
}

func loraName(p string) string { return strings.TrimSuffix(path.Base(p), ".safetensors") }
