// Package config reads and changes config.json, the settings of a stash.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/skodak/sloppator/go/internal/safefile"
)

// LoRA is one .safetensors file on the mlx-serve machine and its scale.
// In config.json it is a two-item array: ["/full/path.safetensors", scale];
// the scale may be left off and defaults to 1. A third item has the rest, where there
// is any: {"optional": true, "note": "…"}.
type LoRA struct {
	Path     string
	Scale    float64
	Optional bool   // used only where it is switched on for a prompt
	Note     string // for the user only: trigger words, what it does
}

// loraMore is the third item of a LoRA in config.json.
type loraMore struct {
	Optional bool   `json:"optional,omitempty"`
	Note     string `json:"note,omitempty"`
}

// MaxLoRAs is how many can be used for one image; a preset may list more.
const MaxLoRAs = 8

func (l *LoRA) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) < 1 || len(raw) > 3 {
		return fmt.Errorf(`lora must be ["/full/path", scale], got %s`, b)
	}
	if err := json.Unmarshal(raw[0], &l.Path); err != nil || strings.TrimSpace(l.Path) == "" {
		return fmt.Errorf(`lora path must be a non-empty string, got %s`, raw[0])
	}
	l.Scale = 1
	if len(raw) > 1 {
		if err := json.Unmarshal(raw[1], &l.Scale); err != nil {
			return fmt.Errorf(`lora scale must be a number, got %s`, raw[1])
		}
	}
	if len(raw) > 2 {
		var m loraMore
		if err := json.Unmarshal(raw[2], &m); err != nil {
			return fmt.Errorf(`lora must be ["/full/path", scale] or ["/full/path", scale, {"optional": true, "note": "text"}], got %s`, b)
		}
		l.Optional, l.Note = m.Optional, m.Note
	}
	return nil
}

func (l LoRA) MarshalJSON() ([]byte, error) {
	out := []any{l.Path, l.Scale}
	if m := (loraMore{l.Optional, l.Note}); m != (loraMore{}) {
		out = append(out, m)
	}
	return json.Marshal(out)
}

// Preset is a model preset: a model with its settings, under a name.
// Zero values are left out of the request so the model's defaults apply.
type Preset struct {
	Model string `json:"model"`
	// Family is one of Families, "" = FamilyOf the model. See WorksLike.
	Family string `json:"family,omitempty"`
	// Language is that of the lyrics, one of Languages, "" = English. See HasLanguage.
	Language string `json:"language,omitempty"`
	// Media is what it makes: Image, Video, Audio, Music or Speech; "" = Image. See Makes.
	Media          string   `json:"media,omitempty"`
	Steps          int      `json:"steps,omitempty"`
	GuidanceScale  *float64 `json:"guidance_scale,omitempty"`
	NegativePrompt string   `json:"negative_prompt,omitempty"`
	LoRAs          []LoRA   `json:"loras,omitempty"`
	// CondGain and CondWeights are the conditioning rebalance of mlx-serve: how strongly the text
	// steers, in all and by layer of the text encoder, as many as CondLayers; nil = 1.
	CondGain    *float64  `json:"cond_gain,omitempty"`
	CondWeights []float64 `json:"cond_weights,omitempty"`
	// Mode is how LTX makes a video, one of VideoModes; "" = OneStage.
	Mode string `json:"mode,omitempty"`
	// Detail is how big MiniMax sees the source images it follows: DetailMax, or "" = DetailMatch.
	Detail string `json:"reference_detail,omitempty"`
	// Color marks its images in the history; "" = none. One of Colors.
	Color string `json:"color,omitempty"`
}

// What is made, in the words of the database ("media").
const (
	Image  = "image"
	Video  = "video"
	Audio  = "audio" // sound effects
	Music  = "music"
	Speech = "speech"
)

// Makes is what the preset is for.
func (p Preset) Makes() string {
	if p.Media == "" {
		return Image
	}
	return p.Media
}

// The modes of LTX, in the words of mlx-serve ("pipeline").
const (
	OneStage   = "one_stage"
	TwoStage   = "two_stage"
	TwoStageHQ = "two_stage_hq"
)

// The details, in the words of mlx-serve ("ref_image_size"): like the video, or as big as the model takes them.
const (
	DetailMatch = "match"
	DetailMax   = "max"
)

// DetailName is its name for people.
func DetailName(id string) string {
	if id == DetailMax {
		return "Maximum detail"
	}
	return "Normal detail"
}

// VideoMode is one of the modes, with its name for people.
type VideoMode struct{ ID, Name string }

// VideoModes from the fastest to the slowest.
var VideoModes = []VideoMode{{OneStage, "1-stage"}, {TwoStage, "2-stage"}, {TwoStageHQ, "2-stage HQ"}}

// ModeName is the name of a mode; one that is not known keeps its id.
func ModeName(id string) string {
	if id == "" {
		id = OneStage
	}
	for _, m := range VideoModes {
		if m.ID == id {
			return m.Name
		}
	}
	return id
}

// VideoMode is the mode the preset has.
func (p Preset) VideoMode() string {
	if p.Mode == "" {
		return OneStage
	}
	return p.Mode
}

// Language is one that ACE sings in, by its code.
type Language struct{ ID, Name string }

// Languages to choose from for lyrics, English first.
var Languages = []Language{{"en", "English"}, {"zh", "Chinese"}, {"cs", "Czech"}, {"da", "Danish"}, {"nl", "Dutch"}, {"fi", "Finnish"}, {"fr", "French"}, {"de", "German"},
	{"el", "Greek"}, {"he", "Hebrew"}, {"hi", "Hindi"}, {"hu", "Hungarian"}, {"it", "Italian"}, {"ja", "Japanese"}, {"ko", "Korean"}, {"no", "Norwegian"}, {"pl", "Polish"},
	{"pt", "Portuguese"}, {"ro", "Romanian"}, {"ru", "Russian"}, {"sk", "Slovak"}, {"es", "Spanish"}, {"sv", "Swedish"}, {"tr", "Turkish"}, {"uk", "Ukrainian"}, {"vi", "Vietnamese"}}

// LanguageName is its name; one that is not known keeps its code.
func LanguageName(id string) string {
	for _, l := range Languages {
		if l.ID == id || id == "" {
			return l.Name
		}
	}
	return id
}

// HasLanguage tells whether the model wants to know the language of the lyrics; the others find out by themselves.
func (p Preset) HasLanguage() bool { return p.WorksLike() == AceStep || p.WorksLike() == AceMusic }

// Used are the LoRAs an image is made with: those not optional, without what is only
// for the user.
func (p Preset) Used() []LoRA {
	var out []LoRA
	for _, l := range p.LoRAs {
		if !l.Optional {
			out = append(out, LoRA{Path: l.Path, Scale: l.Scale})
		}
	}
	return out
}

// Colors are those a model preset can have (app.css has them for light and dark).
var Colors = []string{"red", "orange", "yellow", "green", "teal", "blue", "purple", "pink"}

// Web configures `sloppator --web`.
type Web struct {
	// Listen is the address the web UI binds; default DefaultListen.
	Listen string `json:"listen,omitempty"`
	// Hosts are the extra Host names the web UI answers to, besides IP
	// literals and localhost: exact names, or "*.suffix" for any name under
	// suffix. Default ["*.mpd.test"].
	Hosts []string `json:"hosts,omitempty"`
}

// Chat is the one chat model configuration.
type Chat struct {
	Model string `json:"model"`
	// Temperature is sent only when set; else the server has its own.
	Temperature *float64 `json:"temperature,omitempty"`
	// Thinking lets the model reason before it answers.
	Thinking bool `json:"thinking,omitempty"`
}

type Config struct {
	Endpoint string `json:"endpoint"`
	APIKey   string `json:"api_key,omitempty"`
	// Chat is the model of Ask AI and of the chats. To describe images it has to see.
	Chat Chat `json:"chat"`
	// HideBuiltin leaves the built-in requests out of the menu of Ask AI.
	HideBuiltin bool `json:"hide_builtin_requests,omitempty"`
	// HideAds: sloppator does not advertise itself while the queue works.
	HideAds bool `json:"hide_ads,omitempty"`
	// Paused: the queue makes no more images until resumed; chat jobs go on.
	Paused bool `json:"queue_paused,omitempty"`
	// Defaults name, for each of Image, Video and Audio, the model preset used where
	// neither a folder nor a prompt sets one; see DefaultName. Presets of all three are
	// in one map: a name is there once.
	Defaults map[string]string `json:"defaults,omitempty"`
	Presets  map[string]Preset `json:"presets"`
	// Sizes are the sizes of images and videos offered for every model, the first one chosen;
	// see KeepSizes.
	Sizes Sizes `json:"sizes,omitempty"`
	Web   Web   `json:"web,omitzero"`

	path string
}

// Sizes are "WxH" each; the file has them as [[W, H], ...], older ones as ["WxH", ...].
type Sizes []string

func (s Sizes) MarshalJSON() ([]byte, error) {
	out := [][2]int{}
	for _, size := range s {
		a, b, _ := strings.Cut(size, "x")
		w, err1 := strconv.Atoi(a)
		h, err2 := strconv.Atoi(b)
		if err := errors.Join(err1, err2); err != nil {
			return nil, err
		}
		out = append(out, [2]int{w, h})
	}
	return json.Marshal(out)
}

func (s *Sizes) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("sizes must be [[width, height], ...], got %s", b)
	}
	*s = nil
	for _, r := range raw {
		var size string
		var n []int
		if json.Unmarshal(r, &n) == nil && len(n) == 2 {
			size = fmt.Sprintf("%dx%d", n[0], n[1])
		} else if json.Unmarshal(r, &size) != nil {
			return fmt.Errorf("sizes: each must be [width, height], got %s", r)
		}
		*s = append(*s, size)
	}
	return nil
}

// DefaultSizes are what a stash begins with. The first one is where every new prompt
// starts: small, so quick to try things. Squares, landscapes, portraits, small ones first.
// All are good for videos too (gen.VideoSizes), in shapes that have a small one, so that a video
// made from an image cuts nothing off.
var DefaultSizes = Sizes{"512x512", "640x640", "1024x1024", "768x512", "1024x576", "1536x1024", "1600x896", "1920x1088",
	"512x768", "576x1024", "1024x1536", "896x1600", "1088x1920"}

// KeepSizes writes DefaultSizes into a config without sizes, when its stash is opened.
// From then on they are the user's: another list in a later version changes
// nothing there.
func (c *Config) KeepSizes() (*Config, error) {
	if len(c.Sizes) > 0 {
		return c, nil
	}
	return c.Update(func(n *Config) error {
		if len(n.Sizes) == 0 {
			n.Sizes = slices.Clone(DefaultSizes)
		}
		return nil
	})
}

// SizeList is the sizes to offer, in the order of the config. It is never empty.
func (c *Config) SizeList() []string {
	if len(c.Sizes) == 0 {
		return DefaultSizes
	}
	return c.Sizes
}

// Dir is ~/.sloppator, the folder used without --stash.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".sloppator"), nil
}

// parse reads the file. Older ones have the presets under "configs" and the default one, for
// images, under "default"; Update writes the new names.
func (c *Config) parse(data []byte) error {
	old := struct {
		Configs map[string]Preset
		Default string
	}{}
	if err := errors.Join(json.Unmarshal(data, c), json.Unmarshal(data, &old)); err != nil {
		return err
	}
	if c.Presets == nil {
		c.Presets = old.Configs
	}
	if c.Defaults == nil && old.Default != "" {
		c.SetDefault(Image, old.Default)
	}
	return nil
}

// Load reads config.json in dir. A missing one is written first (created), with just
// the usual address of mlx-serve: package setup chooses the models.
func Load(dir string) (cfg *Config, created bool, err error) {
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg = &Config{Endpoint: DefaultEndpoint}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, false, err
		}
		cfg.Sizes = slices.Clone(DefaultSizes)
		out, _ := json.MarshalIndent(map[string]any{"endpoint": cfg.Endpoint, "sizes": cfg.Sizes}, "", "  ")
		if err := safefile.Write(path, append(out, '\n')); err != nil {
			return nil, false, err
		}
		cfg.path = path
		return cfg, true, cfg.validate()
	}
	if err != nil {
		return nil, false, err
	}
	cfg = &Config{}
	if err := cfg.parse(data); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	cfg.path = path
	if err := cfg.validate(); err != nil {
		return nil, false, err
	}
	return cfg, false, nil
}

func (c *Config) validate() error {
	c.fillEndpoint()
	for _, s := range c.Sizes {
		if !ValidSize(s) {
			return fmt.Errorf("%s: sizes: %s is not a size, e.g. [768, 1344]", c.path, s)
		}
	}
	if c.Web.Listen == "" {
		c.Web.Listen = DefaultListen
	}
	if c.Web.Hosts == nil {
		c.Web.Hosts = []string{"*.mpd.test"}
	}
	for _, h := range c.Web.Hosts {
		if !validHost(h) {
			return fmt.Errorf("%s: web.hosts: %q is not a host name or *.suffix", c.path, h)
		}
	}
	for name, p := range c.Presets {
		if p.Model == "" {
			return fmt.Errorf("%s: model preset %q has no model", c.path, name)
		}
		if len(p.Used()) > MaxLoRAs {
			return fmt.Errorf("%s: model preset %q uses more than %d loras", c.path, name, MaxLoRAs)
		}
		for _, l := range p.LoRAs {
			if !path.IsAbs(l.Path) && !LoRAAlias(l.Path) {
				return fmt.Errorf("%s: model preset %q: lora %q needs its full path on the mlx-serve machine, or a name the server knows it by", c.path, name, l.Path)
			}
		}
	}
	return nil
}

// ValidSize reports whether s looks like "WxH" with positive integers.
func ValidSize(s string) bool {
	w, h, ok := strings.Cut(s, "x")
	if !ok {
		return false
	}
	for _, n := range []string{w, h} {
		v, err := strconv.Atoi(n)
		if err != nil || v <= 0 || v > 8192 {
			return false
		}
	}
	return true
}

// DefaultListen is for browsers on the same machine only.
const DefaultListen = "127.0.0.1:8090"

// SetListen sets web.listen to ADDR or ADDR:PORT; without a port the one there
// stays. "" is the default.
func (c *Config) SetListen(addr string) error {
	if addr == "" {
		c.Web.Listen = ""
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil { // no port, perhaps a bare IPv6 address
		host = strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]")
		if strings.Contains(host, ":") && net.ParseIP(host) == nil {
			return fmt.Errorf("%q is not ADDR or ADDR:PORT, e.g. 0.0.0.0:8090", addr)
		}
		old := c.Web.Listen
		if old == "" {
			old = DefaultListen
		}
		if _, port, err = net.SplitHostPort(old); err != nil {
			return fmt.Errorf("%s: web.listen: %w", c.path, err)
		}
	}
	if n, err := strconv.Atoi(port); host == "" || err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%q is not ADDR or ADDR:PORT, e.g. 0.0.0.0:8090", addr)
	}
	c.Web.Listen = net.JoinHostPort(host, port)
	return nil
}

// SetHosts sets web.hosts to the names in text, between commas or spaces. "" is
// the default.
func (c *Config) SetHosts(text string) error {
	c.Web.Hosts = nil
	for _, h := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		if !validHost(h) {
			return fmt.Errorf("%q is not a name such as mymac.local or *.example.com", h)
		}
		c.Web.Hosts = append(c.Web.Hosts, h)
	}
	return nil
}

func validHost(h string) bool {
	return strings.TrimPrefix(h, "*.") != "" && !strings.ContainsAny(h, "/: ")
}

func (c *Config) Path() string { return c.path }

// ExpandHome makes a path absolute, with a leading ~ as the home folder.
func ExpandHome(d string) (string, error) {
	if d == "~" || strings.HasPrefix(d, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		d = filepath.Join(home, strings.TrimPrefix(d, "~"))
	}
	return filepath.Abs(d)
}

// PresetsFor are the names of those that make media, by name.
func (c *Config) PresetsFor(media string) []string {
	var names []string
	for n, p := range c.Presets {
		if p.Makes() == media {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// Preset is the one with that name if it makes media.
func (c *Config) Preset(media, name string) (Preset, error) {
	p, ok := c.Presets[name]
	if !ok || p.Makes() != media {
		names := c.PresetsFor(media)
		if len(names) == 0 {
			return Preset{}, errors.New("no model preset yet: choose one in Settings")
		}
		return Preset{}, fmt.Errorf("no model preset named %q (there are: %s)", name, strings.Join(names, ", "))
	}
	return p, nil
}
