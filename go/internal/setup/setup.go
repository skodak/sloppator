// Package setup chooses the first models of a new stash from those mlx-serve
// has, so that nobody has to write config.json.
package setup

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
)

// Timeout is how long to wait for the list of models.
const Timeout = 4 * time.Second

// The recommended models. Both work together on a Mac with 24 GB.
const (
	ImageModel = "ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-4bit"
	ChatModel  = "prism-ml/Ternary-Bonsai-2-27B-mlx-2bit"
	VideoModel = "ddalcu/LTX-2.5-MLX-Serve-4bit" // needs more
	SoundModel = "ddalcu/Stable-Audio-3-Small-SFX-MLX-Serve"
	MusicModel = "ddalcu/ACE-Step-1.5-XL-Turbo-MLX-Serve-8bit" // fast, and the only one for albums
)

// known are the image models known to be good. The first one that is there becomes
// the default.
var known = []string{
	ImageModel,
	"ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-8bit",
	"Runpod/FLUX.2-klein-4B-mflux-4bit",
	"ddalcu/Krea-2-Turbo-MLX-Serve-mixed-4-8",
	"mlx-community/flux2-klein-9b-4bit",
}

// knownVideo go before the other LTX models: the first one that is there becomes the default.
var knownVideo = []string{"ddalcu/LTX-2.5-MLX-Serve-4bit", "ddalcu/LTX-2.5-MLX-Serve-8bit"}

// ltx tells the video models that Sloppator is made for, by the last part of their ids.
var ltx = regexp.MustCompile(`(?i)(?:^|/)ltx[^/]*$`)

// videoModels are the LTX models on the server, the default first.
func videoModels(info mlx.Info) []string {
	var out []string
	for _, m := range info.Models {
		if m.Kind == mlx.KindVideo && ltx.MatchString(m.ID) {
			out = append(out, m.ID)
		}
	}
	rank := func(id string) int {
		if i := slices.Index(knownVideo, id); i >= 0 {
			return i
		}
		return len(knownVideo)
	}
	slices.SortStableFunc(out, func(a, b string) int { return rank(a) - rank(b) })
	return out
}

// Choice is a first configuration.
type Choice struct {
	Presets map[string]config.Preset
	Default string // for images
	Video   string // the default for videos; "" = the server has no LTX
	Sound   string // the default for sound effects
	Music   string // the default for music
	Speech  string // the default for speech
	Chat    string // "" = the server has none
}

// Name is what a model preset is called without asking: its Label, else the last part
// of its id (never who made it), with a number when that is taken.
func Name(id string, taken map[string]config.Preset) string {
	name := Label(id)
	if name == "" {
		name = id[strings.LastIndex(id, "/")+1:]
	}
	return Free(name, taken)
}

// Free is a name for a model preset, with a number when it is taken.
func Free(name string, taken map[string]config.Preset) string {
	free := func(name string) bool {
		for other := range taken {
			if strings.EqualFold(other, name) {
				return false
			}
		}
		return true
	}
	if r := []rune(name); len(r) > 60 { // 64 at most, with a number
		name = string(r[:60])
	}
	for base, n := name, 2; !free(name); n++ {
		name = fmt.Sprintf("%s %d", base, n)
	}
	return name
}

// Choose makes a preset for every known image model on the server, or for all
// image models when it knows none; then the smallest is the default. With them come
// all LTX models and those for sound effects, music and speech. Without an image model there are none at all: it is not ready yet.
func Choose(info mlx.Info) Choice {
	c := Choice{Presets: map[string]config.Preset{}}
	add := func(id string) string {
		name := Name(id, c.Presets)
		c.Presets[name] = config.Preset{Model: id}
		return name
	}
	for _, id := range known {
		if info.Has(id) {
			name := add(id)
			if c.Default == "" {
				c.Default = name
			}
		}
	}
	if c.Default == "" {
		var least int64
		for _, m := range info.Models {
			if m.Kind != mlx.KindImage {
				continue
			}
			name := add(m.ID)
			if c.Default == "" || m.Bytes < least {
				c.Default, least = name, m.Bytes
			}
		}
	}
	if len(c.Presets) > 0 {
		for _, id := range videoModels(info) {
			name := Name(id, c.Presets)
			c.Presets[name] = config.Preset{Media: config.Video, Model: id}
			if c.Video == "" {
				c.Video = name
			}
		}
		for _, m := range info.Models {
			if m.Kind == mlx.KindSound {
				name := Name(m.ID, c.Presets)
				c.Presets[name] = config.Preset{Media: config.Audio, Model: m.ID}
				c.Sound = cmp.Or(c.Sound, name)
			}
			if m.Kind == mlx.KindSpeech {
				name := Name(m.ID, c.Presets)
				c.Presets[name] = config.Preset{Media: config.Speech, Model: m.ID}
				// Kokoro is small, fast and has voices to choose from.
				if c.Speech == "" || config.FamilyOf(config.Speech, m.ID) == config.Kokoro {
					c.Speech = name
				}
			}
			if f := config.FamilyOf(config.Music, m.ID); m.Kind == mlx.KindMusic && f != config.MiniMaxMusic {
				name := Name(m.ID, c.Presets)
				c.Presets[name] = config.Preset{Media: config.Music, Model: m.ID}
				// ACE-Step is fast, and plays without lyrics too; MusicModel also makes albums.
				if c.Music == "" || m.ID == MusicModel || f == config.AceStep && c.Presets[c.Music].WorksLike() != f {
					c.Music = name
				}
			}
		}
	}
	c.Chat = chooseChat(info)
	return c
}

func chooseChat(info mlx.Info) string {
	if info.Has(ChatModel) {
		return ChatModel
	}
	// Else the biggest that leaves half of the memory, or just the smallest.
	var fits, least mlx.Model
	for _, m := range info.Models {
		if m.Kind != mlx.KindChat {
			continue
		}
		if m.Bytes <= int64(info.MemoryMiB)<<19 && m.Bytes > fits.Bytes {
			fits = m
		}
		if least.ID == "" || m.Bytes < least.Bytes {
			least = m
		}
	}
	if fits.ID != "" {
		return fits.ID
	}
	return least.ID
}

// ErrNoModels: the server answers, but cannot make images yet.
var ErrNoModels = errors.New("mlx-serve has no image model yet")

// Fill gives a config without model presets for images its first ones. One that has some
// is returned as it is.
func Fill(cfg *config.Config, info mlx.Info) (*config.Config, error) {
	if len(cfg.PresetsFor(config.Image)) > 0 {
		return cfg, nil
	}
	c := Choose(info)
	if len(c.Presets) == 0 {
		return cfg, ErrNoModels
	}
	return cfg.Update(func(n *config.Config) error {
		if len(n.PresetsFor(config.Image)) > 0 {
			return nil // another process was faster
		}
		if n.Presets == nil {
			n.Presets = map[string]config.Preset{}
		}
		had := map[string]bool{}
		for _, media := range []string{config.Video, config.Audio, config.Music, config.Speech} {
			had[media] = len(n.PresetsFor(media)) > 0
		}
		for name, p := range c.Presets {
			if had[p.Makes()] {
				continue // chosen already
			}
			free := Free(name, n.Presets) // of a video preset
			n.Presets[free] = p
			switch name {
			case c.Default:
				n.SetDefault(config.Image, free)
			case c.Video:
				n.SetDefault(config.Video, free)
			case c.Sound:
				n.SetDefault(config.Audio, free)
			case c.Music:
				n.SetDefault(config.Music, free)
			case c.Speech:
				n.SetDefault(config.Speech, free)
			}
		}
		if n.Chat.Model == "" {
			n.Chat.Model = c.Chat
		}
		return nil
	})
}
