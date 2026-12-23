package gen

import (
	"fmt"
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
	// LoRAs are other strengths for LoRAs of the preset, found by their path.
	LoRAs []config.LoRA `json:"loras,omitempty"`
}

// Empty tells that it changes nothing.
func (o *Override) Empty() bool {
	return o == nil || o.Steps == 0 && o.GuidanceScale == nil && o.NegativePrompt == "" && len(o.LoRAs) == 0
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
	p.LoRAs = slices.Clone(p.LoRAs)
	for _, l := range o.LoRAs {
		i := slices.IndexFunc(p.LoRAs, func(x config.LoRA) bool { return x.Path == l.Path })
		if i < 0 {
			return p, fmt.Errorf("the model preset has no LoRA %s any more", l.Path)
		}
		p.LoRAs[i].Scale = l.Scale
	}
	return p, nil
}

func (o *Override) String() string {
	if o.Empty() {
		return ""
	}
	num := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	var out []string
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
	return strings.Join(out, ", ")
}
