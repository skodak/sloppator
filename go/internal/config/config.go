// Package config loads ~/.sloppator/config.json.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// LoRA is one .safetensors file on the mlx-serve machine and its scale.
// In config.json it is a two-item array: ["name", scale]. The name is a file
// relative to lora_dir (".safetensors" may be left off) or an absolute path;
// the scale may be left off and defaults to 1.
type LoRA struct {
	Name  string
	Scale float64
}

func (l *LoRA) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) < 1 || len(raw) > 2 {
		return fmt.Errorf(`lora must be ["name", scale], got %s`, b)
	}
	if err := json.Unmarshal(raw[0], &l.Name); err != nil || strings.TrimSpace(l.Name) == "" {
		return fmt.Errorf(`lora name must be a non-empty string, got %s`, raw[0])
	}
	l.Scale = 1
	if len(raw) == 2 {
		if err := json.Unmarshal(raw[1], &l.Scale); err != nil {
			return fmt.Errorf(`lora scale must be a number, got %s`, raw[1])
		}
	}
	return nil
}

func (l LoRA) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{l.Name, l.Scale})
}

// ResolvedLoRA is a LoRA with its absolute path on the mlx-serve machine.
type ResolvedLoRA struct {
	Path  string
	Scale float64
}

// Preset is one named generation configuration ("default" and others).
// Zero values are left out of the request so the model's defaults apply.
type Preset struct {
	Model          string   `json:"model"`
	DefaultSize    string   `json:"default_size,omitempty"`
	Steps          int      `json:"steps,omitempty"`
	GuidanceScale  *float64 `json:"guidance_scale,omitempty"`
	NegativePrompt string   `json:"negative_prompt,omitempty"`
	LoRAs          []LoRA   `json:"loras,omitempty"`
}

// Web configures `sloppator --web`.
type Web struct {
	// Listen is the address the web UI binds; default 127.0.0.1:8090 (the
	// port MPD_HTTP_PORT in mpd.env must name for the mpd front door).
	Listen string `json:"listen,omitempty"`
	// Hosts are the extra Host names the web UI answers to, besides IP
	// literals and localhost: exact names, or "*.suffix" for any name under
	// suffix. Default ["*.mpd.test"].
	Hosts []string `json:"hosts,omitempty"`
}

// Chat is the one chat model configuration.
type Chat struct {
	Model string `json:"model"`
}

// Config is the whole config file.
type Config struct {
	Endpoint string `json:"endpoint"`
	APIKey   string `json:"api_key,omitempty"`
	// DataDir is no longer a setting: everything is in the folder of
	// config.json (--stash). Read only to refuse one that says otherwise.
	DataDir string `json:"data_dir,omitempty"`
	// LoRADir is the absolute folder on the mlx-serve machine (the Mac) that
	// relative lora names are resolved against.
	LoRADir string `json:"lora_dir"`
	// Chat is the text model (vision-capable for image-to-text) used to
	// write, improve and describe prompts.
	Chat    Chat              `json:"chat"`
	Configs map[string]Preset `json:"configs"`
	// Sizes are the image sizes offered; none = DefaultSizes.
	Sizes []string `json:"sizes,omitempty"`
	Web   Web      `json:"web,omitzero"`

	path string
}

// DefaultSizes are offered when the config has no sizes: about one megapixel
// in the usual shapes, and two small squares for drafts.
var DefaultSizes = []string{"1024x1024", "768x768", "512x512", "832x1248", "1248x832", "1344x768", "768x1344"}

// SizeList is the sizes to offer, in the order of the config.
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

func defaults() *Config {
	return &Config{
		Endpoint: "http://127.0.0.1:11234",
		Chat:     Chat{Model: "ddalcu/Qwen4-35B-A3B-MLX-Serve-8bit"},
		Configs: map[string]Preset{
			"default": {
				Model:       "ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-8bit",
				DefaultSize: "1024x1024",
			},
		},
		Sizes: DefaultSizes,
	}
}

// Load reads config.json in dir, writing a default one first if it is
// missing. created reports whether the default was just written.
func Load(dir string) (cfg *Config, created bool, err error) {
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg = defaults()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, false, err
		}
		out, _ := json.MarshalIndent(cfg, "", "  ")
		if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
			return nil, false, err
		}
		cfg.path = path
		return cfg, true, cfg.validate()
	}
	if err != nil {
		return nil, false, err
	}
	cfg = &Config{}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	cfg.path = path
	if err := cfg.checkDataDir(dir); err != nil {
		return nil, false, err
	}
	return cfg, false, cfg.validate()
}

func (c *Config) validate() error {
	if c.Endpoint == "" {
		return fmt.Errorf("%s: endpoint is empty", c.path)
	}
	for _, s := range c.Sizes {
		if !ValidSize(s) {
			return fmt.Errorf("%s: sizes: %q is not WxH, e.g. 768x1344", c.path, s)
		}
	}
	if c.Web.Listen == "" {
		c.Web.Listen = "127.0.0.1:8090"
	}
	if c.Web.Hosts == nil {
		c.Web.Hosts = []string{"*.mpd.test"}
	}
	for _, h := range c.Web.Hosts {
		if strings.TrimPrefix(h, "*.") == "" || strings.ContainsAny(h, "/: ") {
			return fmt.Errorf("%s: web.hosts: %q is not a host name or *.suffix", c.path, h)
		}
	}
	if c.LoRADir != "" && !path.IsAbs(c.LoRADir) {
		return fmt.Errorf("%s: lora_dir must be an absolute path on the mlx-serve machine: %q", c.path, c.LoRADir)
	}
	for name, p := range c.Configs {
		if p.Model == "" {
			return fmt.Errorf("%s: config %q has no model", c.path, name)
		}
		if p.DefaultSize != "" && !ValidSize(p.DefaultSize) {
			return fmt.Errorf("%s: config %q: default_size must be WxH, e.g. 1024x1024: %q", c.path, name, p.DefaultSize)
		}
		if len(p.LoRAs) > 8 {
			return fmt.Errorf("%s: config %q has more than 8 loras", c.path, name)
		}
		if _, err := c.ResolveLoRAs(p); err != nil {
			return fmt.Errorf("%s: config %q: %w", c.path, name, err)
		}
	}
	return nil
}

// ResolveLoRAs turns the preset's lora names into absolute paths on the
// mlx-serve machine. Paths there are always slash-separated (macOS), so this
// uses package path, not filepath.
func (c *Config) ResolveLoRAs(p Preset) ([]ResolvedLoRA, error) {
	out := make([]ResolvedLoRA, 0, len(p.LoRAs))
	for _, l := range p.LoRAs {
		name := l.Name
		if !strings.HasSuffix(strings.ToLower(name), ".safetensors") {
			name += ".safetensors"
		}
		if !path.IsAbs(name) {
			if c.LoRADir == "" {
				return nil, fmt.Errorf("lora %q is relative but lora_dir is not set", l.Name)
			}
			name = path.Join(c.LoRADir, name)
		}
		out = append(out, ResolvedLoRA{Path: path.Clean(name), Scale: l.Scale})
	}
	return out, nil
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

// SetListen overrides web.listen for this run with ADDR or ADDR:PORT; without
// a port the configured one stays.
func (c *Config) SetListen(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil { // no port, perhaps a bare IPv6 address
		host = strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]")
		if strings.Contains(host, ":") && net.ParseIP(host) == nil {
			return fmt.Errorf("%q is not ADDR or ADDR:PORT, e.g. 0.0.0.0:8090", addr)
		}
		if _, port, err = net.SplitHostPort(c.Web.Listen); err != nil {
			return fmt.Errorf("%s: web.listen: %w", c.path, err)
		}
	}
	if n, err := strconv.Atoi(port); host == "" || err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%q is not ADDR or ADDR:PORT, e.g. 0.0.0.0:8090", addr)
	}
	c.Web.Listen = net.JoinHostPort(host, port)
	return nil
}

// SetEndpoint overrides the mlx-serve address for this run.
func (c *Config) SetEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("%q is not an address of mlx-serve, e.g. http://127.0.0.1:11234", endpoint)
	}
	c.Endpoint = endpoint
	return nil
}

// Path is the config file's location.
func (c *Config) Path() string { return c.path }

// checkDataDir refuses a data_dir that points to another folder: ignoring it
// would hide the images kept there. The old default means nothing: it stays
// in the file when the folder is moved and opened with --stash.
func (c *Config) checkDataDir(dir string) error {
	if c.DataDir == "" {
		return nil
	}
	d, err := ExpandHome(c.DataDir)
	if err != nil {
		return err
	}
	def, err := Dir()
	if err != nil {
		return err
	}
	if d == def || d == filepath.Clean(dir) {
		return nil
	}
	return fmt.Errorf("%s: data_dir (%s) is no longer a setting: put config.json and the data in one folder, remove the line, and start with --stash=FOLDER", c.path, c.DataDir)
}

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

// Preset returns the named configuration.
func (c *Config) Preset(name string) (Preset, error) {
	p, ok := c.Configs[name]
	if !ok {
		names := make([]string, 0, len(c.Configs))
		for n := range c.Configs {
			names = append(names, n)
		}
		sort.Strings(names)
		return Preset{}, fmt.Errorf("no config %q in %s (have: %s)", name, c.path, strings.Join(names, ", "))
	}
	return p, nil
}
