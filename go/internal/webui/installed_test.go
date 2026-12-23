package webui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
)

func TestInstalledText(t *testing.T) {
	scale := 0.8
	c := &config.Config{Defaults: map[string]string{"image": "pic"}, Presets: map[string]config.Preset{
		"pic":  {Model: "x/pic", Steps: 8, LoRAs: []config.LoRA{{Path: "/home/me/skin.safetensors", Scale: 0.5, Note: "softer\nskin"}, {Path: "flux/ink", Scale: 1, Optional: true}}},
		"gone": {Model: "x/gone"},
	}}
	c.Chat.Model = "x/chat"
	info := mlx.Info{Named: true, Models: []mlx.Model{{ID: "x/pic", Kind: mlx.KindImage}, {ID: "x/new", Kind: mlx.KindImage, Bytes: 5e9}, {ID: "x/chat", Kind: mlx.KindChat}},
		LoRAs: []mlx.LoRA{{ID: "flux/ink", Models: []string{"x/pic"}, Scale: &scale, Triggers: []string{"nk"}}, {ID: "any"}}}
	got := installedText(c, info, true)
	for _, want := range []string{
		"- gone: model x/gone; which is missing on the server; the model's own number of steps\n",
		"- pic: the default; model x/pic; 8 steps; LoRA always on: skin.safetensors, strength 0.5 (softer skin); optional LoRA: flux/ink, strength 1\n",
		"without a model preset:\n- x/new (5.0 GB)\n\nChat", "- x/chat, the one in use\n",
		"- flux/ink; for x/pic; strength 0.8; trigger words: nk; in a model preset\n", "- any\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if got := installedText(c, mlx.Info{}, false); !strings.Contains(got, "did not answer") || strings.Contains(got, "missing") {
		t.Error(got)
	}
	if got := installedText(c, mlx.Info{}, true); !strings.Contains(got, "does not list its LoRAs") {
		t.Error(got)
	}
}

// Only a personality with "support" in its name is told what is installed.
func TestSupportKnowsWhatIsInstalled(t *testing.T) {
	s, _, c, fake := aiServer(t)
	for _, name := range []string{"Support guy", "Good bloke"} {
		must(t, c.act("/chats", url.Values{"text": {"What have I got?"}, "personality": {name}}), 204)
		fake.answer = "This."
		drain(s)
		sys := fake.chats[len(fake.chats)-1].Messages[0].Content.(string)
		if strings.Contains(sys, "model qwen") != (name == "Support guy") {
			t.Errorf("%s: %s", name, sys)
		}
	}
}
