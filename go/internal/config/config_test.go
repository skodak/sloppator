package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoRAErrors(t *testing.T) {
	// An alias, a name mlx-serve knows a LoRA by, is kept as it is.
	var a Config
	if err := json.Unmarshal([]byte(`{"endpoint":"x","presets":{"a":{"model":"m","loras":[["anime-v2",1]]}}}`), &a); err != nil || a.validate() != nil {
		t.Errorf("alias: %v %v", err, a.validate())
	}
	if a.Presets["a"].LoRAs[0].Path != "anime-v2" {
		t.Errorf("alias became %q", a.Presets["a"].LoRAs[0].Path)
	}
	// What is not usual goes into a third item, and comes back; the rest stays as it was.
	for _, body := range []string{`["/a",1]`, `["/a",0.5,{"optional":true}]`, `["/a",1,{"optional":true,"note":"trigger: x"}]`} {
		var l LoRA
		if err := json.Unmarshal([]byte(body), &l); err != nil {
			t.Error(err)
		}
		if out, _ := json.Marshal(l); string(out) != body {
			t.Errorf("%s became %s", body, out)
		}
	}
	for body, want := range map[string]string{
		`[["~/a.safetensors",1]]`:   "needs its full path",
		`[["a.safetensors",1]]`:     "needs its full path",
		`[{"path":"/a","scale":1}]`: `lora must be ["/full/path", scale]`,
		`[["/a","high"]]`:           "lora scale must be a number",
		`[["/a",1,2]]`:              `lora must be ["/full/path", scale]`,
	} {
		var c Config
		err := json.Unmarshal([]byte(`{"endpoint":"x","presets":{"a":{"model":"m","loras":`+body+`}}}`), &c)
		if err == nil {
			err = c.validate()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", body, err, want)
		}
	}
}

func TestSizes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	load := func(sizes string) (*Config, error) {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"endpoint": "http://mac:1", "configs": {"default": {"model": "x"}}`+sizes+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		c, _, err := Load(dir)
		return c, err
	}
	c, err := load("")
	if err != nil || !slices.Equal(c.SizeList(), DefaultSizes) {
		t.Errorf("none: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config.json")); strings.Contains(string(b), "sizes") {
		t.Error("reading wrote them")
	}
	if c, err = c.KeepSizes(); err != nil || len(c.Sizes) != len(DefaultSizes) {
		t.Errorf("%v %v", c, err)
	}
	// Written down at once, so that a later list of defaults changes nothing here.
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	var file struct {
		Sizes [][2]int `json:"sizes"`
	}
	if err := json.Unmarshal(b, &file); err != nil || len(file.Sizes) != len(DefaultSizes) || file.Sizes[1] != [2]int{1024, 1024} {
		t.Errorf("file: %s %v", b, err)
	}
	for _, own := range []string{`["640x640", "512x768"]`, `[[640, 640], [512, 768]]`} {
		if c, err := load(`, "sizes": ` + own); err != nil || !slices.Equal(c.SizeList(), []string{"640x640", "512x768"}) {
			t.Errorf("own %s: %v", own, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config.json")); !strings.Contains(string(b), "[[640, 640]") {
		t.Errorf("own sizes were touched: %s", b)
	}
	for _, bad := range []string{`[[640]]`, `[[0, 5]]`, `[[1.5, 2]]`, `7`} {
		if _, err := load(`, "sizes": ` + bad); err == nil || !strings.Contains(err.Error(), "sizes") {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if _, err := load(`, "sizes": ["big"]`); err == nil || !strings.Contains(err.Error(), "sizes") {
		t.Errorf("bad size: %v", err)
	}
}

func TestSetListen(t *testing.T) {
	for in, want := range map[string]string{
		"0.0.0.0":        "0.0.0.0:8091",
		"0.0.0.0:9000":   "0.0.0.0:9000",
		"localhost":      "localhost:8091",
		"::1":            "[::1]:8091",
		"[::1]":          "[::1]:8091",
		"[::]:9000":      "[::]:9000",
		":9000":          "",
		"0.0.0.0:":       "",
		"0.0.0.0:http":   "",
		"0.0.0.0:99999":  "",
		"http://0.0.0.0": "",
	} {
		c := &Config{Web: Web{Listen: "127.0.0.1:8091"}}
		err := c.SetListen(in)
		if want == "" {
			if err == nil {
				t.Errorf("SetListen(%q) = %q, want an error", in, c.Web.Listen)
			}
			continue
		}
		if err != nil || c.Web.Listen != want {
			t.Errorf("SetListen(%q) = %q, %v; want %q", in, c.Web.Listen, err, want)
		}
	}
}

func TestSetHosts(t *testing.T) {
	c := &Config{}
	if err := c.SetHosts("MyMac.local, *.example.com  a"); err != nil || !slices.Equal(c.Web.Hosts, []string{"mymac.local", "*.example.com", "a"}) {
		t.Errorf("%v %v", c.Web.Hosts, err)
	}
	if err := c.SetHosts(""); err != nil || c.Web.Hosts != nil {
		t.Errorf("%v %v", c.Web.Hosts, err)
	}
	for _, bad := range []string{"http://a", "a:8090", "*."} {
		if err := c.SetHosts(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// --listen and --hosts are written; another change leaves them, and a running
// server, alone.
func TestUpdateWeb(t *testing.T) {
	dir := t.TempDir()
	c, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	n, err := c.Update(func(n *Config) error { return errors.Join(n.SetListen("0.0.0.0"), n.SetHosts("mymac.local")) })
	if err != nil || n.Web.Listen != "0.0.0.0:8090" {
		t.Fatal(n, err)
	}
	if n, err = c.Update(func(n *Config) error { n.HideAds, n.Paused = true, true; return nil }); err != nil || n.Web.Listen != DefaultListen {
		t.Fatal(n, err)
	}
	if c, _, err = Load(dir); err != nil || !c.Paused || c.Web.Listen != "0.0.0.0:8090" || !slices.Equal(c.Web.Hosts, []string{"mymac.local"}) {
		t.Fatal(c, err)
	}
	if _, err = c.Update(func(n *Config) error { return errors.Join(n.SetListen(""), n.SetHosts("")) }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config.json")); strings.Contains(string(b), "web") {
		t.Errorf("%s", b)
	}
}

func TestParseSizes(t *testing.T) {
	got, err := ParseSizes(" 1024 x 768\n\n512X512\r\n640×480\n512x512\n")
	if err != nil || !slices.Equal(got, Sizes{"1024x768", "512x512", "640x480"}) {
		t.Errorf("%v %v", got, err)
	}
	if got, err := ParseSizes(" \n"); err != nil || !slices.Equal(got, DefaultSizes) {
		t.Errorf("empty: %v %v", got, err)
	}
	for _, bad := range []string{"1024x768\nbig", "1024x768\n512", "1024x768\n9000x512", "1024x768\n-5x512", "1024x768\n1x2x3"} {
		if _, err := ParseSizes(bad); err == nil || !strings.HasPrefix(err.Error(), "line 2:") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
