package webui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
)

func TestAdvanced(t *testing.T) {
	s, st := newTestServer(t)
	g := 2.5
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen", Steps: 8, GuidanceScale: &g, NegativePrompt: "blurry",
		LoRAs: []config.LoRA{{Path: "/l/a.safetensors", Scale: 1}, {Path: "/l/b.safetensors", Scale: 0.5}}}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.get("/"+q), 200, `name="steps" size="6" inputmode="numeric" autocomplete="off" placeholder="8"`, `placeholder="2.5"`, `placeholder="blurry"`,
		`>b.safetensors</span>`, `placeholder="0.5"`, `hx-get="/dlg/preset/new?copy=default"`)
	generate := func(more url.Values) int {
		form := url.Values{"asap": {"1"}, "text": {"a fox"}, "seeds": {"7"}, "lora": {"/l/a.safetensors", "/l/b.safetensors"}, "scale": {"", ""}}
		for k, v := range more {
			form[k] = v
		}
		return c.act("/prompts/"+itoa(p.ID)+"/generate"+q, form).Code
	}
	all := url.Values{"steps": {" 20 "}, "guidance": {"3,5"}, "negative": {"ugly"}, "scale": {"", "0"}}
	if code := generate(all); code != 200 {
		t.Fatal(code)
	}
	must(t, c.get("/col/pjobs"+q), 200, "default seed 7, 20 steps, cfg 3.5, negative prompt, LoRA ×0")
	if code := generate(nil); code != 200 {
		t.Fatal(code)
	}
	drain(s)
	r := fake.reqs[0]
	if r.Steps != 20 || *r.GuidanceScale != 3.5 || r.NegativePrompt != "ugly" || len(r.LoRAScales) != 2 || r.LoRAScales[0] != 1 || r.LoRAScales[1] != 0 {
		t.Errorf("sent %+v", r)
	}
	r = fake.reqs[1]
	if r.Steps != 8 || *r.GuidanceScale != 2.5 || r.NegativePrompt != "blurry" || r.LoRAScales[1] != 0.5 {
		t.Errorf("the changes stuck: %+v", r)
	}
	imgs, _ := st.Images(p.ID)
	if i := imgs[1]; i.Steps != 20 || *i.GuidanceScale != 3.5 || i.NegativePrompt != "ugly" || i.LoRAs[1].Scale != 0 || !strings.Contains(string(i.Request), `"steps":20`) {
		t.Errorf("recorded %+v", i)
	}
	must(t, c.get("/"+q+"&image="+itoa(imgs[1].ID)), 200, "20 steps", "cfg 3.5", `title="Negative prompt: ugly"`)

	for _, bad := range []url.Values{{"steps": {"x"}}, {"steps": {"0"}}, {"guidance": {"-1"}}, {"scale": {"much", ""}}, {"lora": {"/l/gone.safetensors"}, "scale": {"1"}}} {
		if code := generate(bad); code != 400 {
			t.Errorf("%v: %d", bad, code)
		}
	}
	if n := drain(s); n != 0 {
		t.Errorf("%d jobs from bad settings", n)
	}

	// As a new model preset.
	all.Set("copy", "default")
	all["lora"] = []string{"/l/a.safetensors", "/l/b.safetensors"}
	must(t, c.get("/dlg/preset/new?"+all.Encode()), 200, `value="default copy"`, `name="steps" value="20"`, `name="guidance" value="3,5"`, `name="negative" value="ugly"`, `name="scale" value=""`, `name="scale" value="0"`)
	all.Set("name", "bold")
	if rec := c.act("/settings/preset/new", all); rec.Code != 204 {
		t.Fatalf("copy: %d %s", rec.Code, rec.Body)
	}
	if g := s.cfg().Presets["bold"]; g.Steps != 20 || *g.GuidanceScale != 3.5 || g.NegativePrompt != "ugly" || g.LoRAs[0].Scale != 1 || g.LoRAs[1].Scale != 0 {
		t.Errorf("%+v", g)
	}
}
