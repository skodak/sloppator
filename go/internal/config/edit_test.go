package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdate(t *testing.T) {
	dir := t.TempDir()
	c, created, err := Load(dir)
	if err != nil || !created || c.Endpoint != DefaultEndpoint || len(c.Presets) != 0 {
		t.Fatalf("new: %+v %v %v", c, created, err)
	}
	if _, err := c.Preset(Image, "default"); err == nil || !strings.Contains(err.Error(), "Settings") {
		t.Errorf("no models: %v", err)
	}
	file := filepath.Join(dir, "config.json")
	before := `{"endpoint": "http://mac:1", "api_key": "k", "sizes": ["64x64"], "mine": {"a": 1},
		"web": {"listen": "127.0.0.1:9"}, "configs": {"default": {"model": "x", "loras": [["/l/a.safetensors", 0.5]]}}}`
	if err := os.WriteFile(file, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, _, err = Load(dir); err != nil {
		t.Fatal(err)
	}
	if err := c.SetListen("127.0.0.1:77"); err != nil {
		t.Fatal(err)
	}
	n, err := c.Update(func(n *Config) error {
		if n.Endpoint != "http://mac:1" {
			t.Errorf("edits %s, not the file", n.Endpoint)
		}
		n.Presets["b"], n.Chat.Model, n.APIKey = Preset{Model: "y"}, "chat", ""
		n.SetDefault(Image, "b")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// A running server keeps its address; the old config is untouched.
	if n.Endpoint != "http://mac:1" || n.Web.Listen != "127.0.0.1:77" || n.DefaultName(Image) != "b" || len(c.Presets) != 1 {
		t.Errorf("%+v", n)
	}
	f, _, err := Load(dir)
	if err != nil || f.Endpoint != "http://mac:1" || f.Web.Listen != "127.0.0.1:9" || f.Sizes[0] != "64x64" ||
		f.APIKey != "" || f.Chat.Model != "chat" || f.Presets["default"].LoRAs[0].Scale != 0.5 {
		t.Errorf("file: %+v %v", f, err)
	}
	now, _ := os.ReadFile(file)
	if !strings.Contains(string(now), `"mine"`) {
		t.Errorf("an unknown setting is gone: %s", now)
	}
	if strings.Contains(string(now), `"configs"`) || !strings.Contains(string(now), `"presets"`) {
		t.Errorf("the old name of the presets stays: %s", now)
	}
	if b, _ := os.ReadFile(file + ".bak"); string(b) != before {
		t.Errorf("backup: %s", b)
	}
	for _, edit := range []func(*Config) error{
		func(*Config) error { return errors.New("no") },
		func(n *Config) error { n.Presets["bad"] = Preset{}; return nil },
	} {
		if _, err := c.Update(edit); err == nil {
			t.Error("a bad edit passed")
		}
	}
	if b, _ := os.ReadFile(file); string(b) != string(now) {
		t.Error("a bad edit was written")
	}
}

func TestDefaultName(t *testing.T) {
	p := Preset{Model: "m"}
	for want, c := range map[string]*Config{
		"default": {},
		"a":       {Presets: map[string]Preset{"b": p, "a": p}, Defaults: map[string]string{"image": "gone"}},
		"b":       {Presets: map[string]Preset{"b": p, "default": p}, Defaults: map[string]string{"image": "b"}},
	} {
		if got := c.DefaultName(Image); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	if got := (&Config{Presets: map[string]Preset{"a": p, "default": p}}).DefaultName(Image); got != "default" {
		t.Errorf("old file: %s", got)
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"mac.local":             "http://mac.local:11234",
		" 10.0.0.2:99 ":         "http://10.0.0.2:99",
		"http://mac:1/v1/":      "http://mac:1",
		"https://x.example/llm": "https://x.example/llm",
		"ftp://x":               "",
		"http://mac:112344":     "",
		"mac:0":                 "",
		"mac:65535":             "http://mac:65535",
		"":                      "",
		"http://u:p@x":          "",
	} {
		if got, err := CleanEndpoint(in); got != want || (err == nil) != (want != "") {
			t.Errorf("endpoint %q: %q %v", in, got, err)
		}
	}
	for in, want := range map[string]string{
		"/l/a.safetensors":                "/l/a.safetensors",
		` "/l/my a.SafeTensors" `:         "/l/my a.SafeTensors",
		`/l/my\ a.safetensors`:            "/l/my a.safetensors",
		"file:///l/my%20a.safetensors":    "/l/my a.safetensors",
		"a.safetensors":                   "",
		"anime-style":                     "anime-style",
		" org/anime_v2:1 ":                "org/anime_v2:1",
		"my style":                        "",
		"~/a.safetensors":                 "",
		"/l/folder":                       "",
		"https://x.example/a.safetensors": "",
	} {
		if got, err := CleanLoRA(in); got != want || (err == nil) != (want != "") {
			t.Errorf("lora %q: %q %v", in, got, err)
		}
	}
}

// One list for each kind of result, with a default of its own; a preset without "media", and
// "default" of an older file, are for images.
func TestPresetKinds(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.json")
	os.WriteFile(file, []byte(`{"default": "b", "presets": {"a": {"model": "x"}, "b": {"model": "y"},
		"clip": {"model": "v", "media": "video"}, "song": {"model": "s", "media": "audio"}}}`), 0o600)
	c, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.PresetsFor(Image), " "); got != "a b" || c.DefaultName(Image) != "b" || c.DefaultName(Video) != "clip" {
		t.Errorf("%q, %q, %q", got, c.DefaultName(Image), c.DefaultName(Video))
	}
	if _, err := c.Preset(Image, "clip"); err == nil {
		t.Error("a video preset for an image")
	}
	if c, err = c.Update(func(n *Config) error { n.SetDefault(Audio, "song"); return nil }); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(file)
	if s := string(out); strings.Contains(s, `"default":`) || !strings.Contains(s, `"media": "video"`) {
		t.Error(s)
	}
	if c, _, err = Load(dir); err != nil || c.Defaults[Image] != "b" || c.Defaults[Audio] != "song" {
		t.Error(c, err)
	}
}
