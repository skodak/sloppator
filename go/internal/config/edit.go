package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/skodak/sloppator/go/internal/safefile"
)

// DefaultEndpoint is where mlx-serve listens on the same machine.
const DefaultEndpoint = "http://127.0.0.1:11234"

// Update changes config.json: edit gets what the file says now, and only the
// settings that the UI has are written back, so anything else in the file
// stays. The file before is kept as config.json.bak. It returns the new config to
// use; c itself does not change, as jobs may be reading it.
func (c *Config) Update(edit func(*Config) error) (*Config, error) {
	if c.path == "" { // tests: nothing on disk
		n := *c
		n.Presets, n.Defaults = maps.Clone(c.Presets), maps.Clone(c.Defaults)
		if err := edit(&n); err != nil {
			return nil, err
		}
		if err := n.validate(); err != nil {
			return nil, err
		}
		return &n, nil
	}
	file, err := filepath.EvalSymlinks(c.path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	n := &Config{path: c.path}
	raw := map[string]json.RawMessage{}
	if err := errors.Join(n.parse(data), json.Unmarshal(data, &raw)); err != nil {
		return nil, fmt.Errorf("%s: %w", c.path, err)
	}
	delete(raw, "configs") // the old names, see parse
	delete(raw, "default")
	n.fillEndpoint()
	was := n.Web
	if err := edit(n); err != nil {
		return nil, err
	}
	web := n.Web // before validate fills in the defaults
	webSet := web.Listen != was.Listen || !slices.Equal(web.Hosts, was.Hosts)
	if err := n.validate(); err != nil {
		return nil, err
	}
	set := func(key string, v any, empty bool) error {
		if empty {
			delete(raw, key)
			return nil
		}
		b, err := json.Marshal(v)
		raw[key] = b
		return err
	}
	if err := errors.Join(
		set("endpoint", n.Endpoint, false),
		set("api_key", n.APIKey, n.APIKey == ""),
		set("chat", n.Chat, n.Chat == Chat{}),
		set("hide_builtin_requests", true, !n.HideBuiltin),
		set("hide_ads", true, !n.HideAds),
		set("queue_paused", true, !n.Paused),
		set("defaults", n.Defaults, len(n.Defaults) == 0),
		set("sizes", n.Sizes, len(n.Sizes) == 0),
		set("presets", n.Presets, len(n.Presets) == 0),
	); err != nil {
		return nil, err
	}
	if webSet {
		if err := set("web", web, web.Listen == "" && len(web.Hosts) == 0); err != nil {
			return nil, err
		}
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := safefile.Write(file+".bak", data); err != nil {
		return nil, err
	}
	if err := safefile.Write(file, append(out, '\n')); err != nil {
		return nil, err
	}
	if !webSet { // a running server stays where it is
		n.Web = c.Web
	}
	return n, nil
}

func (c *Config) fillEndpoint() {
	if c.Endpoint == "" {
		c.Endpoint = DefaultEndpoint
	}
}

// DefaultName is the model preset for media where nothing else is set: the chosen
// one, else "default", as older files have it, else the first by name.
func (c *Config) DefaultName(media string) string {
	names := c.PresetsFor(media)
	if name := c.Defaults[media]; slices.Contains(names, name) {
		return name
	}
	if len(names) > 0 && !slices.Contains(names, "default") {
		return names[0]
	}
	return "default"
}

// SetDefault chooses the default for media.
func (c *Config) SetDefault(media, name string) {
	if c.Defaults == nil {
		c.Defaults = map[string]string{}
	}
	c.Defaults[media] = name
}

// CleanEndpoint completes a typed address: "mac.local" is enough.
func CleanEndpoint(s string) (string, error) {
	s = strings.TrimSpace(s)
	typed := s
	bare := !strings.Contains(s, "://")
	if bare {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" {
		return "", fmt.Errorf("%q is not an address of mlx-serve, e.g. %s", typed, DefaultEndpoint)
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("%s is not a port: they go from 1 to 65535, and mlx-serve has 11234", p)
		}
	}
	if bare && u.Port() == "" {
		u.Host += ":11234"
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/v1")
	u.Fragment = ""
	return u.String(), nil
}

// SetEndpoint sets the address of mlx-serve, "" for the usual one. A key belongs to its
// server: another address does not get the old one.
func (c *Config) SetEndpoint(addr string) error {
	to := DefaultEndpoint
	if addr != "" {
		var err error
		if to, err = CleanEndpoint(addr); err != nil {
			return err
		}
	}
	if to != c.Endpoint {
		c.Endpoint, c.APIKey = to, ""
	}
	return nil
}

// SetAPIKey sets the key for that server, "" for none.
func (c *Config) SetAPIKey(key string) error {
	c.APIKey = key
	return nil
}

// maxSizes bounds the menus of sizes.
const maxSizes = 100

// ParseSizes reads a list of sizes as typed, one WxH on a line. An empty one is
// DefaultSizes.
func ParseSizes(text string) (Sizes, error) {
	var out Sizes
	for i, line := range strings.Split(text, "\n") {
		s := strings.ToLower(strings.Join(strings.Fields(line), ""))
		if s == "" {
			continue
		}
		w, h, _ := strings.Cut(strings.ReplaceAll(s, "×", "x"), "x")
		a, err1 := strconv.Atoi(w)
		b, err2 := strconv.Atoi(h)
		size := fmt.Sprintf("%dx%d", a, b)
		if err1 != nil || err2 != nil || !ValidSize(size) {
			return nil, fmt.Errorf("line %d: %q is not a size, such as 1024x768", i+1, strings.TrimSpace(line))
		}
		if !slices.Contains(out, size) {
			out = append(out, size)
		}
	}
	if len(out) > maxSizes {
		return nil, fmt.Errorf("at most %d sizes", maxSizes)
	}
	if len(out) == 0 {
		return slices.Clone(DefaultSizes), nil
	}
	return out, nil
}

// CheckName is the rule for names of model presets.
func CheckName(name string) error {
	if name == "" || len([]rune(name)) > 64 || name != strings.TrimSpace(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("the name must have 1 to 64 characters")
	}
	return nil
}

// CleanLoRA turns what people paste into a full path: with quotes, as
// file://, or with the backslashes the Terminal puts in. Or it is an alias
// (LoRAAlias), kept as it is. The file is on the machine of mlx-serve, so
// nothing here can check that it exists.
func CleanLoRA(s string) (string, error) {
	p := strings.TrimSpace(s)
	if len(p) > 1 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	} else if rest, ok := strings.CutPrefix(p, "file://"); ok {
		if u, err := url.PathUnescape(strings.TrimPrefix(rest, "localhost")); err == nil {
			p = u
		}
	} else {
		p = strings.ReplaceAll(p, `\ `, " ")
	}
	if !path.IsAbs(p) {
		if !LoRAAlias(p) {
			return "", fmt.Errorf("LoRA %q: the full path is needed, starting with /, as it is on the computer with mlx-serve, or a name the server knows it by", s)
		}
		return p, nil
	}
	if !strings.HasSuffix(strings.ToLower(p), ".safetensors") {
		return "", fmt.Errorf("LoRA %q: the path must end with the file, name.safetensors", s)
	}
	return path.Clean(p), nil
}

// LoRAAlias reports whether s can be a name that mlx-serve knows a LoRA by, instead
// of its path: one word, not a file name, home path or address, which are mistakes.
func LoRAAlias(s string) bool {
	return s != "" && len(s) <= 200 && !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "~") &&
		!strings.Contains(s, "://") && !strings.HasSuffix(strings.ToLower(s), ".safetensors") &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}
