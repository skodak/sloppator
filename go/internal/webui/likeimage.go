package webui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// likeImage is what the browser fills into the bar of a new prompt that starts from an
// image: the settings of the image where they are not those of its model preset.
type likeImage struct {
	Prompt   int64             `json:"prompt"`
	URL      string            `json:"url"`
	Seed     string            `json:"seed"`
	Size     string            `json:"size,omitempty"`
	Advanced map[string]string `json:"advanced,omitempty"` // by name of the field
	Scales   map[string]string `json:"scales,omitempty"`   // of LoRAs, by path
	Say      string            `json:"say,omitempty"`      // what could not be kept
}

// settingsOf tells how to get the settings of the image from its model preset as it is now.
func settingsOf(img store.Image, p config.Preset) (l likeImage) {
	l.Seed, l.Size = strconv.FormatInt(img.Seed, 10), img.Size
	l.Advanced, l.Scales = map[string]string{}, map[string]string{}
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
	own := imageLoRAs(img)
	path := func(x config.LoRA) string { return x.Path }
	if !slices.EqualFunc(own, p.LoRAs, func(a, b config.LoRA) bool { return path(a) == path(b) }) {
		lost = append(lost, "the LoRAs")
	} else {
		for i, x := range own {
			if x.Scale != p.LoRAs[i].Scale {
				l.Scales[x.Path] = num(x.Scale)
			}
		}
	}
	if len(lost) > 0 {
		l.Say = "Its model preset is different now. Not kept: " + strings.Join(lost, ", ") + "."
	}
	return l
}

// handleImageLike makes a new prompt from the text of an image, and answers with the
// settings to generate that image again, to go on from there.
func (s *Server) handleImageLike(w http.ResponseWriter, r *http.Request) {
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
	if from.Edits() || img.Prompt == "" {
		http.Error(w, "The text of an edit does not describe the picture.", http.StatusBadRequest)
		return
	}
	name := img.PresetName
	preset, known := s.cfg().Presets[name]
	if !known {
		name = ""
	}
	p, err := s.st.PromptFromImage(img, name)
	if err != nil {
		fail(w, err)
		return
	}
	var out likeImage
	if known {
		out = settingsOf(img, preset)
	} else {
		out = likeImage{Seed: strconv.FormatInt(img.Seed, 10), Size: img.Size, Say: "The model preset " + img.PresetName + " is not in Settings any more: another one is used."}
	}
	out.Prompt, out.URL = p.ID, sel{Folder: p.FolderID, Prompt: p.ID}.URL()
	s.settle()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
