package webui

import (
	"fmt"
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
		return c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, form).Code
	}
	all := url.Values{"steps": {" 20 "}, "guidance": {"3,5"}, "negative": {"ugly"}, "scale": {"", "0"}}
	if code := generate(all); code != 200 {
		t.Fatal(code)
	}
	must(t, c.get("/col/strip"+q), 200, "default seed 7, 20 steps, cfg 3.5, negative prompt, LoRA ×0")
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

// The LoRAs of a preset, switched on and off beside Generate and in "Make again".
func TestOptionalLoRAs(t *testing.T) {
	s, st := newTestServer(t)
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen", LoRAs: []config.LoRA{
		{Path: "/l/a.safetensors", Scale: 1}, {Path: "/l/b.safetensors", Scale: 0.5, Optional: true, Note: "trigger: bbb"}, {Path: "/l/c.safetensors", Scale: 0.7}}}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.get("/"+q), 200, `name="lon" value="/l/a.safetensors" checked`, `name="lon" value="/l/b.safetensors" autocomplete`, `<span class="loranote">trigger: bbb</span>`)
	sent := func() string {
		t.Helper()
		fake.reqs = nil
		drain(s)
		if len(fake.reqs) != 1 {
			t.Fatalf("%d requests", len(fake.reqs))
		}
		return strings.ReplaceAll(fmt.Sprint(fake.reqs[0].LoRAPaths, fake.reqs[0].LoRAScales), ".safetensors", "")
	}
	all := []string{"/l/a.safetensors", "/l/b.safetensors", "/l/c.safetensors"}
	generate := func(scales []string, on ...string) {
		t.Helper()
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"asap": {"1"}, "text": {"a fox"}, "seeds": {"7"}, "lora": all, "scale": scales, "lonset": {"1"}, "lon": on}), 200)
	}
	none := []string{"", "", ""}
	generate(none, all[0], all[2])
	if got := sent(); got != "[/l/a /l/c] [1 0.7]" {
		t.Error(got)
	}
	generate([]string{"9", "0.6", ""}, all[1], all[2])
	must(t, c.get("/col/strip"+q), 200, "LoRA ×0.6, with b, without a")
	if got := sent(); got != "[/l/b /l/c] [0.6 0.7]" {
		t.Error(got)
	}
	generate(none)
	if got := sent(); got != "[] []" {
		t.Error(got)
	}
	// "Fork prompt" switches them as they were.
	imgs, _ := st.Images(p.ID)
	l := settingsOf(imgs[1], s.cfg().Presets["default"])
	if l.Say != "" || fmt.Sprint(l.Switch, l.Scales) != "map[/l/a.safetensors:off /l/b.safetensors:on] map[/l/b.safetensors:0.6]" {
		t.Errorf("%+v", l)
	}
	// A copy as a new preset has them like that too.
	must(t, c.act("/settings/preset/new", url.Values{"copy": {"default"}, "name": {"bold"}, "lora": all, "scale": none, "lonset": {"1"}, "lon": {all[1]}}), 204)
	s.cfg().Web.Listen = "" // filled in by the save: it names the cookie
	if g := s.cfg().Presets["bold"].LoRAs; !g[0].Optional || g[1].Optional || g[1].Note != "trigger: bbb" || !g[2].Optional {
		t.Errorf("%+v", g)
	}

	// Made again: the image's are ticked, the others of its preset are there to add.
	img := imgs[1]
	must(t, c.get("/dlg/image/"+itoa(img.ID)+"/redraw?pick=lora"), 200, `name="ron" value="0" autocomplete`, `name="ron" value="1" checked`, `name="ron" value="2" checked`, `name="rscale" value="0.6"`)
	again := func(code int, scales []string, on ...string) {
		t.Helper()
		must(t, c.act("/images/"+itoa(img.ID)+"/again", url.Values{"how": {"regenerate"}, "rcount": {"1"}, "sameseed": {"1"}, "rlora": all, "rscale": scales, "ronset": {"1"}, "ron": on}), code)
	}
	as := []string{"1", "0.6", "0.7"}
	again(400, as, "1", "2") // the same picture
	again(204, as, "0", "1", "2")
	if got := sent(); got != "[/l/a /l/b /l/c] [1 0.6 0.7]" {
		t.Error(got)
	}
	again(204, []string{"bad", "0.6", ""}, "1")
	if got := sent(); got != "[/l/b] [0.6]" {
		t.Error(got)
	}
	again(204, as)
	if got := sent(); got != "[] []" {
		t.Error(got)
	}
	if s.cfg().Presets["default"].LoRAs[0].Optional || s.cfg().Presets["default"].LoRAs[1].Scale != 0.5 {
		t.Error("the preset itself changed")
	}
}

// The global gain and layer weights of Krea and FLUX.2, in the model preset and beside Generate.
func TestCondRebalance(t *testing.T) {
	s, st := newTestServer(t)
	gain := 1.5
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"krea": {Model: "ddalcu/Krea-2-Turbo", CondGain: &gain}, "qwen": {Model: "qwen"}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	generate := func(code int, more url.Values) {
		t.Helper()
		form := url.Values{"asap": {"1"}, "text": {"a possum"}, "seeds": {"7"}, "preset": {"krea"}}
		for k, v := range more {
			form[k] = v
		}
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, form), code)
	}
	generate(200, nil)
	must(t, c.get("/"+q), 200, `name="gain" size="6" inputmode="decimal" autocomplete="off" placeholder="1.5"`, `placeholder="12 numbers, 1 each" data-noown`)
	twelve := "1 1 1 1 1 1 1 1 1 1 1,0.5"
	generate(200, url.Values{"gain": {"2"}, "weights": {twelve}})
	must(t, c.get("/col/strip"+q), 200, "gain 2, layer weights")
	for _, bad := range []url.Values{{"weights": {"1 1 1"}}, {"gain": {"-1"}}, {"weights": {strings.Replace(twelve, "0.5", "x", 1)}}} {
		generate(400, bad)
	}
	generate(200, url.Values{"preset": {"qwen"}, "gain": {"2"}}) // no such field for it
	drain(s)
	if len(fake.reqs) != 3 {
		t.Fatalf("%d requests", len(fake.reqs))
	}
	if r := fake.reqs[0]; *r.CondGain != 1.5 || r.CondWeights != nil {
		t.Errorf("the preset's: %+v", r)
	}
	if r := fake.reqs[1]; *r.CondGain != 2 || fmt.Sprint(r.CondWeights) != "[1 1 1 1 1 1 1 1 1 1 1 0.5]" {
		t.Errorf("changed: %+v", r)
	}
	if r := fake.reqs[2]; r.CondGain != nil || r.CondWeights != nil {
		t.Errorf("another model: %+v", r)
	}

	imgs, _ := st.Images(p.ID) // newest first
	img := imgs[1]
	must(t, c.get("/dlg/image/"+itoa(img.ID)+"/info"), 200, "Global gain", "1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0.5")
	// "Fork prompt" types them in; where the preset has none, 1 is the model's own.
	if l := settingsOf(img, s.cfg().Presets["krea"]); l.Say != "" || l.Advanced["gain"] != "2" || l.Advanced["weights"] != "1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0.5" {
		t.Errorf("%+v", l)
	}
	if l := settingsOf(imgs[2], config.Preset{Model: "ddalcu/Krea-2-Turbo"}); l.Advanced["gain"] != "1.5" {
		t.Errorf("%+v", l)
	}
	if l := settingsOf(img, s.cfg().Presets["qwen"]); !strings.Contains(l.Say, "the global gain, the layer weights") {
		t.Errorf("%+v", l)
	}

	// As a new model preset, and in Settings.
	must(t, c.get("/dlg/preset/new?copy=krea&gain=2&weights="+url.QueryEscape(twelve)), 200, `name="gain" value="2"`, `value="`+twelve+`"`)
	must(t, c.act("/settings/preset/new", url.Values{"copy": {"krea"}, "name": {"bold"}, "gain": {"2"}, "weights": {twelve}}), 204)
	s.cfg().Web.Listen = ""
	if g := s.cfg().Presets["bold"]; *g.CondGain != 2 || len(g.CondWeights) != 12 {
		t.Errorf("%+v", g)
	}
	must(t, c.get("/?settings=preset&preset=bold"), 200, `name="gain" value="2"`, `name="weights" value="1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0.5"`)
	must(t, c.act("/settings/preset", url.Values{"old": {"bold"}, "name": {"bold"}, "model": {"ddalcu/Krea-2-Turbo"}, "gain": {""}, "weights": {"1 2 3"}}), 200, "this model takes 12 numbers, not 3")
}

// Krea 2 Turbo takes no guidance, and so no negative prompt: mlx-serve refuses the one, the other does nothing.
func TestNoGuidance(t *testing.T) {
	s, st := newTestServer(t)
	g := 4.0
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"turbo": {Model: "ddalcu/Krea-2-Turbo", GuidanceScale: &g, NegativePrompt: "blurry"}, "raw": {Model: "ddalcu/Krea-2-Raw"}}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	generate := func(code int, form url.Values) {
		t.Helper()
		form.Set("asap", "1")
		form.Set("text", "a possum")
		form.Set("seeds", "7")
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, form), code)
	}
	generate(200, url.Values{"preset": {"turbo"}})
	if rec := c.get("/" + q); strings.Contains(rec.Body.String(), `name="guidance"`) || strings.Contains(rec.Body.String(), `name="negative"`) {
		t.Error("offered for the Turbo")
	}
	generate(400, url.Values{"preset": {"turbo"}, "guidance": {"3"}})
	generate(200, url.Values{"preset": {"raw"}, "guidance": {"3"}})
	must(t, c.get("/"+q), 200, `name="guidance"`, `name="negative"`)
	must(t, c.get("/?settings=preset&preset=turbo"), 200, `name="gain"`)
	if rec := c.get("/?settings=preset&preset=turbo"); strings.Contains(rec.Body.String(), `name="guidance"`) {
		t.Error("offered in Settings")
	}
	drain(s)
	if len(fake.reqs) != 2 || fake.reqs[0].GuidanceScale != nil || fake.reqs[0].NegativePrompt != "" || *fake.reqs[1].GuidanceScale != 3 {
		t.Fatalf("%+v", fake.reqs)
	}
	imgs, _ := st.Images(p.ID)
	turbo := imgs[1]
	if turbo.GuidanceScale != nil || turbo.NegativePrompt != "" {
		t.Errorf("recorded %+v", turbo)
	}
	again := url.Values{"how": {"regenerate"}, "rcount": {"1"}, "steps": {"6"}, "guidance": {"3"}}
	must(t, c.act("/images/"+itoa(turbo.ID)+"/again", again), 400, "takes no guidance")
	again.Del("guidance")
	must(t, c.act("/images/"+itoa(turbo.ID)+"/again", again), 204)
	// To the Turbo from the Raw: without the guidance of the Raw's image.
	raw := imgs[0]
	must(t, c.act("/images/"+itoa(raw.ID)+"/again", url.Values{"how": {"regenerate"}, "rcount": {"1"}, "rpreset": {"turbo"}}), 204)
	fake.reqs = nil
	drain(s)
	if len(fake.reqs) != 2 || fake.reqs[1].GuidanceScale != nil || fake.reqs[1].Steps != 0 {
		t.Errorf("%+v", fake.reqs)
	}
}
