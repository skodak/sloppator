package webui

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
)

// installed tells a chat model that gives support what there is: the model presets, and the models and LoRAs
// of the server as they are now.
func (s *Server) installed(ctx context.Context) string {
	info, why := s.askInfo(ctx)
	return installedText(s.cfg(), info, why == "")
}

func installedText(c *config.Config, info mlx.Info, online bool) string {
	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	line("What is installed for this user now, from Sloppator. You do know this, and only this: what is not listed is not there. Use these exact names.")
	line("\nModel presets:")
	names := slices.Sorted(maps.Keys(c.Presets))
	used := map[string]bool{}
	for _, name := range names {
		p := c.Presets[name]
		used[p.Model] = true
		var x []string
		if p.Makes() == config.Video {
			x = append(x, "for video")
		} else if p.Makes() == config.Audio {
			x = append(x, "for sound effects")
		} else if p.Makes() == config.Music {
			x = append(x, "for music")
		} else if p.Makes() == config.Speech {
			x = append(x, "for speech")
		} else if p.Makes() != config.Image {
			x = append(x, "for "+p.Makes()+", which Sloppator cannot make yet")
		}
		if name == c.DefaultName(p.Makes()) {
			x = append(x, "the default")
		}
		x = append(x, "model "+p.Model)
		if online && !info.Has(p.Model) {
			x = append(x, "which is missing on the server")
		}
		if p.Makes() == config.Video && gen.HasModes(p) {
			x = append(x, "mode "+config.ModeName(p.Mode))
		}
		if p.Detail == config.DetailMax && gen.TakesPictures(p) {
			x = append(x, "source images in maximum detail")
		}
		if p.Steps > 0 {
			x = append(x, fmt.Sprintf("%d steps", p.Steps))
		} else {
			x = append(x, "the model's own number of steps")
		}
		if p.GuidanceScale != nil {
			x = append(x, "guidance "+num(*p.GuidanceScale))
		}
		for _, l := range p.LoRAs {
			how := "LoRA always on: "
			if l.Optional {
				how = "optional LoRA: "
			}
			n := l.Path
			if strings.HasPrefix(n, "/") {
				n = path.Base(n)
			}
			how += n + ", strength " + num(l.Scale)
			if note := strings.Join(strings.Fields(l.Note), " "); note != "" {
				how += " (" + note + ")"
			}
			x = append(x, how)
		}
		line("- %s: %s", name, strings.Join(x, "; "))
	}
	if len(c.Presets) == 0 {
		line("- none yet")
	}
	if !online {
		line("\nmlx-serve did not answer when it was asked for its models and LoRAs, so these are not known now.")
		return b.String()
	}
	list := func(head, kind string) {
		var x []string
		for _, m := range info.Of(kind) {
			switch {
			case kind != mlx.KindChat && used[m.ID]:
			case kind == mlx.KindChat && m.ID == c.Chat.Model:
				x = append(x, "- "+named(m)+", the one in use")
			default:
				x = append(x, "- "+named(m))
			}
		}
		if len(x) == 0 {
			x = []string{"- none"}
		}
		line("\n%s:\n%s", head, strings.Join(x, "\n"))
	}
	list("Other image models on the server, without a model preset", mlx.KindImage)
	if slices.ContainsFunc(info.Models, func(m mlx.Model) bool { return m.Kind == mlx.KindVideo }) {
		list("Other video models on the server, without a model preset", mlx.KindVideo)
	}
	if slices.ContainsFunc(info.Models, func(m mlx.Model) bool { return m.Kind == mlx.KindSound }) {
		list("Other models for sound effects on the server, without a model preset", mlx.KindSound)
	}
	if slices.ContainsFunc(info.Models, func(m mlx.Model) bool { return m.Kind == mlx.KindMusic }) {
		list("Other music models on the server, without a model preset", mlx.KindMusic)
	}
	if slices.ContainsFunc(info.Models, func(m mlx.Model) bool { return m.Kind == mlx.KindSpeech }) {
		list("Other speech models on the server, without a model preset", mlx.KindSpeech)
	}
	list("Chat models on the server", mlx.KindChat)
	if !info.Named {
		line("\nThe server does not list its LoRAs: there may be more files than those in the model presets.")
		return b.String()
	}
	line("\nLoRAs on the server:")
	for _, l := range info.LoRAs {
		x := []string{l.ID}
		switch {
		case l.Models == nil:
		case len(l.Models) == 0:
			x = append(x, "fits none of the models")
		default:
			x = append(x, "for "+strings.Join(l.Models, ", "))
		}
		if l.Scale != nil {
			x = append(x, "strength "+num(*l.Scale))
		}
		if len(l.Triggers) > 0 {
			x = append(x, "trigger words: "+strings.Join(l.Triggers, ", "))
		}
		if slices.ContainsFunc(names, func(n string) bool {
			return slices.ContainsFunc(c.Presets[n].LoRAs, func(o config.LoRA) bool { return o.Path == l.ID })
		}) {
			x = append(x, "in a model preset")
		}
		line("- %s", strings.Join(x, "; "))
	}
	if len(info.LoRAs) == 0 {
		line("- none")
	}
	return b.String()
}
