// Package setup chooses the first models of a new stash from those mlx-serve
// has, so that nobody has to write config.json.
package setup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
)

// Timeout is how long to wait for the list of models.
const Timeout = 4 * time.Second

// known are the image models with a good name of their own, smallest first.
var known = []struct{ id, name string }{
	{SmallImage, "flux-klein-4b"},
	{"ddalcu/Krea-2-Turbo-MLX-Serve-mixed-4-8", "krea-turbo"},
	{"mlx-community/flux2-klein-9b-4bit", "flux-klein-9b"},
	{"ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-4bit", "qwen-4bit"},
	{BigImage, "qwen-8bit"},
}

// What to use with little and with much memory.
const (
	SmallImage = "Runpod/FLUX.2-klein-4B-mflux-4bit"
	BigImage   = "ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-8bit"

	SmallChat = "prism-ml/Ternary-Bonsai-2-27B-mlx-2bit"
	BigChat   = "ddalcu/Qwen4-35B-A3B-MLX-Serve-8bit"
)

// Memory from which the big models are the first choice. The image and the
// chat model should fit together.
const (
	bigImageMiB = 48 << 10
	bigChatMiB  = 96 << 10
)

// Choice is a first configuration.
type Choice struct {
	Presets map[string]config.Preset
	Default string
	Chat    string // "" = the server has none
}

// Name is what an image model is called without asking: its usual short name or
// the last part of its id, made different from those in taken.
func Name(id string, taken map[string]config.Preset) string {
	free := func(name string) bool {
		for other := range taken {
			if strings.EqualFold(other, name) {
				return false
			}
		}
		return true
	}
	name := id[strings.LastIndex(id, "/")+1:]
	for _, k := range known {
		if k.id == id {
			name = k.name
		}
	}
	if !free(name) && strings.Contains(id, "/") {
		name = strings.ReplaceAll(id, "/", "-")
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
// image models when it knows none. The default is the smallest, unless the
// machine says it has the memory for more.
func Choose(info mlx.Info) Choice {
	c := Choice{Presets: map[string]config.Preset{}}
	add := func(name, id string) { c.Presets[name] = config.Preset{Model: id, DefaultSize: "1024x1024"} }
	var names []string // smallest first
	for _, k := range known {
		if info.Has(k.id) {
			add(k.name, k.id)
			names = append(names, k.name)
		}
	}
	if len(names) > 0 {
		c.Default = names[0]
		if info.MemoryMiB >= bigImageMiB {
			c.Default = names[len(names)-1]
		}
	} else {
		var least int64
		for _, m := range info.Models {
			if m.Kind != mlx.KindImage {
				continue
			}
			name := Name(m.ID, c.Presets)
			add(name, m.ID)
			if c.Default == "" || m.Bytes < least {
				c.Default, least = name, m.Bytes
			}
		}
	}
	c.Chat = chooseChat(info)
	return c
}

func chooseChat(info mlx.Info) string {
	if info.MemoryMiB >= bigChatMiB && info.Has(BigChat) {
		return BigChat
	}
	if info.Has(SmallChat) {
		return SmallChat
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

// Fill gives a config without image models its first ones. One that has some
// is returned as it is.
func Fill(cfg *config.Config, info mlx.Info) (*config.Config, error) {
	if len(cfg.Configs) > 0 {
		return cfg, nil
	}
	c := Choose(info)
	if len(c.Presets) == 0 {
		return cfg, ErrNoModels
	}
	return cfg.Update(func(n *config.Config) error {
		if len(n.Configs) > 0 {
			return nil // another process was faster
		}
		n.Configs, n.Default = c.Presets, c.Default
		if n.Chat.Model == "" {
			n.Chat.Model = c.Chat
		}
		return nil
	})
}

// Auto asks the server and fills the config: for the CLI, where nobody can
// be asked.
func Auto(ctx context.Context, cfg *config.Config) (*config.Config, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	info, err := (&mlx.Client{Endpoint: cfg.Endpoint, APIKey: cfg.APIKey}).Info(ctx)
	if err != nil {
		return cfg, err
	}
	return Fill(cfg, info)
}
