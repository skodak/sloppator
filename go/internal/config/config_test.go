package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoRAsParseAndResolve(t *testing.T) {
	var c Config
	err := json.Unmarshal([]byte(`{
		"endpoint": "http://x",
		"lora_dir": "/Users/me/loras",
		"configs": {"a": {"model": "m", "loras": [
			["detail", 0.8],
			["sub/style.safetensors"],
			["/abs/other.SafeTensors", -0.5]
		]}}
	}`), &c)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	got, err := c.ResolveLoRAs(c.Configs["a"])
	if err != nil {
		t.Fatal(err)
	}
	want := []ResolvedLoRA{
		{"/Users/me/loras/detail.safetensors", 0.8},
		{"/Users/me/loras/sub/style.safetensors", 1},
		{"/abs/other.SafeTensors", -0.5},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("lora %d: got %v, want %v", i, got[i], want[i])
		}
	}

	out, _ := json.Marshal(c.Configs["a"].LoRAs[0])
	if string(out) != `["detail",0.8]` {
		t.Errorf("marshal: %s", out)
	}
}

func TestLoRAErrors(t *testing.T) {
	for body, want := range map[string]string{
		`{"endpoint":"x","configs":{"a":{"model":"m","loras":[["rel",1]]}}}`:               "lora_dir is not set",
		`{"endpoint":"x","lora_dir":"rel","configs":{}}`:                                   "lora_dir must be an absolute",
		`{"endpoint":"x","configs":{"a":{"model":"m","loras":[{"path":"/a","scale":1}]}}}`: `lora must be ["name", scale]`,
		`{"endpoint":"x","configs":{"a":{"model":"m","loras":[["/a","high"]]}}}`:           "lora scale must be a number",
		`{"endpoint":"x","configs":{"a":{"model":"m","loras":[["/a",1,2]]}}}`:              `lora must be ["name", scale]`,
	} {
		var c Config
		err := json.Unmarshal([]byte(body), &c)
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
	if c, err := load(""); err != nil || !slices.Equal(c.SizeList(), DefaultSizes) {
		t.Errorf("none: %v", err)
	}
	if c, err := load(`, "sizes": ["640x640", "512x768"]`); err != nil || !slices.Equal(c.SizeList(), []string{"640x640", "512x768"}) {
		t.Errorf("own: %v", err)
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
		"":               "",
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

func TestSetEndpoint(t *testing.T) {
	for in, ok := range map[string]bool{
		"http://127.0.0.1:11234": true, "https://mac.example/x": true,
		"": false, "127.0.0.1:11234": false, "mac:11234": false, "http://": false, "http://:11234": false,
	} {
		if err := new(Config).SetEndpoint(in); (err == nil) != ok {
			t.Errorf("SetEndpoint(%q): %v", in, err)
		}
	}
}
