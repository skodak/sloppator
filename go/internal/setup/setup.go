// Package setup chooses the first models of a new stash from those mlx-serve
// has, so that nobody has to write config.json.
package setup

import (
	"errors"
	"fmt"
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

// Choice is a first configuration.
type Choice struct {
	Presets map[string]config.Preset
	Default string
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
// image models when it knows none; then the smallest is the default.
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

// Fill gives a config without model presets its first ones. One that has some
// is returned as it is.
func Fill(cfg *config.Config, info mlx.Info) (*config.Config, error) {
	if len(cfg.Presets) > 0 {
		return cfg, nil
	}
	c := Choose(info)
	if len(c.Presets) == 0 {
		return cfg, ErrNoModels
	}
	return cfg.Update(func(n *config.Config) error {
		if len(n.Presets) > 0 {
			return nil // another process was faster
		}
		n.Presets, n.Default = c.Presets, c.Default
		if n.Chat.Model == "" {
			n.Chat.Model = c.Chat
		}
		return nil
	})
}
