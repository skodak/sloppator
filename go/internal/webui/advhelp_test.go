package webui

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// Every field above Generate has its help, and every family named there is one.
func TestAdvHelpText(t *testing.T) {
	for _, label := range []string{"How it works", "Steps", "Guidance", "Negative prompt", "Global gain", "Layer weights", "Mode", "Source images", "Language of the lyrics", "LoRAs"} {
		if tp := advHelpTopics[label]; tp == nil || strings.TrimSpace(tp.all) == "" {
			t.Errorf("no help of %s", label)
		}
	}
	for label, tp := range advHelpTopics {
		for f := range tp.families {
			if !config.IsFamily(config.Image, f) && !config.IsFamily(config.Video, f) && !config.IsFamily(config.Music, f) {
				t.Errorf("%s: no family %q", label, f)
			}
		}
	}
	if got := advFields(store.Prompt{Media: store.MediaImage}, config.Preset{Model: "ddalcu/Krea-2-Turbo", LoRAs: []config.LoRA{{Path: "a"}}}); strings.Join(got, ", ") != "How it works, Steps, Global gain, Layer weights, LoRAs" {
		t.Error(got)
	}
}

func TestAdvHelpPanel(t *testing.T) {
	s, st := newTestServer(t)
	scale := 0.8
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{
		"krea": {Model: "ddalcu/Krea-2-Turbo", LoRAs: []config.LoRA{{Path: "krea/ink", Scale: 1}, {Path: "/l/plain.safetensors", Scale: 0.5, Optional: true}, {Path: "/l/noted.safetensors", Scale: 1, Note: "softer skin"}}},
		"qwen": {Model: "x/Qwen-Image-2.1-Turbo"}}
	s.cfg().Defaults = map[string]string{"image": "qwen"}
	s.models.info = mlx.Info{Named: true, LoRAs: []mlx.LoRA{{ID: "krea/ink", Models: []string{"ddalcu/Krea-2-Turbo"}, Scale: &scale, Range: &[2]float64{0.6, 1}, Triggers: []string{"nk style", `"q"`}}}}
	s.models.at, s.models.endpoint, s.models.key = time.Now(), s.cfg().Endpoint, s.cfg().APIKey
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	help := "/prompts/" + itoa(p.ID) + "/advhelp"

	// The default, for a prompt without its own.
	body := must(t, c.get(help+"?preset="), 200, "<b>qwen</b>", "(Qwen-Image family)", "<h3>Guidance</h3>", "Qwen-Image Turbo needs about 8", `data-preset=""`)
	if strings.Contains(body, "Global gain") || strings.Contains(body, "Krea 2 Turbo") {
		t.Error("not for Qwen")
	}
	// The one chosen, before it is saved.
	body = must(t, c.get(help+"?preset=krea&lora=krea%2Fink"), 200, "(Krea family)", "<h3>Layer weights</h3>", "Krea takes 12 layers", "6, 7 and 8",
		`<code class="ahpath">krea/ink</code>`, "recommended 0.8 · works from 0.6 to 1", `data-copyword="nk style"`, `data-copyword="&#34;q&#34;"`,
		`<section class="ahlora" tabindex="-1" autofocus>`, `<p class="ahnote">softer skin</p>`, "optional")
	if strings.Contains(body, "<h3>Guidance</h3>") || strings.Count(body, "autofocus") != 1 {
		t.Error("guidance for the Turbo, or more than one LoRA in focus")
	}
	must(t, c.get(help+"?preset=gone"), 400)

	// Beside Generate: the button, and a mark only on the LoRAs with more to tell.
	must(t, c.act("/prompts/"+itoa(p.ID)+"/preset"+q, url.Values{"preset": {"krea"}}), 200)
	body = must(t, c.get("/"+q), 200, `data-advhelpfor="`+itoa(p.ID)+`"`, `aria-label="About ink"`, `aria-label="About noted.safetensors"`)
	if strings.Contains(body, `aria-label="About plain.safetensors"`) || strings.Contains(body, "softer skin") {
		t.Error("a mark without a note, or the note in the row")
	}
	must(t, c.get(help), 200, "<b>krea</b>") // the prompt's own now
}
