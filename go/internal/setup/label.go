package setup

import (
	"regexp"
	"strings"
)

// Models have only ids, and everybody who packs one writes them differently. mlx-serve
// shows better names in its own window, but does not tell them, so these are made here,
// spelled as in its list of downloads (seen 2026-12-23); its list of what is on the
// disk makes them from the ids too, and worse ("Fasth 3 Omni").

// families are the models known by name: how the last part of an id begins, and what it is called.
var families = []struct {
	re   *regexp.Regexp
	name string
}{
	{regexp.MustCompile(`(?i)^qwen-?image`), "Qwen-Image"},
	{regexp.MustCompile(`(?i)^flux[.-]?2-?klein`), "FLUX.2-klein"},
	{regexp.MustCompile(`(?i)^flux[.-]?(\d(?:\.\d)?)`), "FLUX.$1"},
	{regexp.MustCompile(`(?i)^krea`), "Krea"},
	{regexp.MustCompile(`(?i)^z-?image`), "Z-Image"},
	{regexp.MustCompile(`(?i)^moss-?image`), "MOSS-Image"},
	{regexp.MustCompile(`(?i)^mage-?flow`), "Mage-Flow"},
	{regexp.MustCompile(`(?i)^ming-?image`), "Ming-Image"},
	{regexp.MustCompile(`(?i)^minimax-?h3-?image`), "MiniMax-H3-Image"},
	{regexp.MustCompile(`(?i)^minimax-?h3`), "MiniMax-H3"},
	{regexp.MustCompile(`(?i)^fast-?h3`), "FastH3"},
	{regexp.MustCompile(`(?i)^ltx(?:-?video)?`), "LTX-Video"},
	{regexp.MustCompile(`(?i)^stable-?audio-?(\d(?:\.\d)?)`), "Stable Audio $1"},
	{regexp.MustCompile(`(?i)^ace-?step`), "ACE-Step"},
	{regexp.MustCompile(`(?i)^ace-?music`), "ACE-Music"},
	{regexp.MustCompile(`(?i)^heartmula`), "HeartMuLa"},
	{regexp.MustCompile(`(?i)^yue-?(\d?)`), "YuE$1"},
	{regexp.MustCompile(`(?i)^minimax-?music`), "MiniMax Music"},
	{regexp.MustCompile(`(?i)^ming-?(\d(?:\.\d)?)-?tts`), "Ming-$1-tts"},
	{regexp.MustCompile(`(?i)^kokoro`), "Kokoro"},
	{regexp.MustCompile(`(?i)^idol`), "Idol"},
	{regexp.MustCompile(`(?i)^(?:ternary-)?bonsai`), "Bonsai"},
	{regexp.MustCompile(`(?i)^qwen3-?tts(?:-12hz)?`), "Qwen3-TTS"},
	{regexp.MustCompile(`(?i)^qwen(\d+(?:\.\d+)?)`), "Qwen$1"},
	{regexp.MustCompile(`(?i)^mimo`), "MiMo"},
	{regexp.MustCompile(`(?i)^inkling`), "Inkling"},
	{regexp.MustCompile(`(?i)^gemma`), "Gemma"},
	{regexp.MustCompile(`(?i)^lfm(\d+(?:\.\d+)?)`), "LFM$1"},
}

var (
	noise   = regexp.MustCompile(`(?i)^(mlx|serve|mflux)$`) // how it was packed
	bits    = regexp.MustCompile(`(?i)^(?:q(\d)|(\d)-?bit)$`)
	billion = regexp.MustCompile(`(?i)^(a?\d+(?:\.\d+)?)b$`)
	mixed   = regexp.MustCompile(`(?i)-mixed-(\d)-(\d)(?:-?bit)?`)
	words   = map[string]string{"turbo": "Turbo", "edit": "Edit", "base": "Base", "lightning": "Lightning", "design": "Design", "small": "Small", "medium": "Medium", "xl": "XL", "sfx": "SFX"}
)

// Label is the name of a model for people: "Qwen-Image 2.1 Turbo 4-bit" for
// "ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-4bit"; "" when its family is not known. Words it
// does not know stay, as they may tell two models apart.
func Label(id string) string {
	id = strings.ReplaceAll(id[strings.LastIndex(id, "/")+1:], "_", "-")
	for _, f := range families {
		m := f.re.FindStringSubmatchIndex(id)
		if m == nil {
			continue
		}
		out := []string{string(f.re.ExpandString(nil, f.name, id, m))}
		quant := ""
		rest := id[m[1]:]
		if q := mixed.FindStringSubmatch(rest); q != nil {
			quant, rest = "mixed-"+q[1]+"/"+q[2], mixed.ReplaceAllString(rest, "")
		}
		for _, w := range strings.Split(rest, "-") {
			if w == "" || noise.MatchString(w) {
				continue
			}
			if q := bits.FindStringSubmatch(w); q != nil {
				quant = q[1] + q[2] + "-bit"
			} else if known := words[strings.ToLower(w)]; known != "" {
				out = append(out, known)
			} else if billion.MatchString(w) {
				w = strings.ToUpper(w)
				if last := len(out) - 1; w[0] == 'A' && billion.MatchString(out[last]) {
					out[last] += "-" + w // 35B-A3B: how many of them are active
				} else {
					out = append(out, w)
				}
			} else {
				out = append(out, w)
			}
		}
		if quant != "" {
			out = append(out, quant)
		}
		return strings.Join(out, " ")
	}
	return ""
}
