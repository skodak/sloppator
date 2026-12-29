package webui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
)

func TestImageInfo(t *testing.T) {
	s, st := newTestServer(t)
	g := 3.5
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Presets = map[string]config.Preset{"styled": {Model: "qwen", GuidanceScale: &g, NegativePrompt: "ugly <b>",
		LoRAs: []config.LoRA{{Path: "/l/a.safetensors", Scale: 0.8}}}}
	s.SetClient(&fakeMLX{t: t, png: pngBytes(t)})
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _ := st.CreateEmptyPrompt(f.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"asap": {"1"}, "preset": {"styled"}, "text": {"a fox\n\n in snow "}, "seeds": {"7"}, "size": {"512x512"}}), 200)
	drain(s)
	imgs, _ := st.Images(p.ID)
	path := "/dlg/image/" + itoa(imgs[0].ID) + "/info"
	must(t, c.get("/"+q+"&image="+itoa(imgs[0].ID)), 200, `data-info="`+itoa(imgs[0].ID)+`"`, "data-infostage")
	body := must(t, c.get(path), 200, "<dt>Guidance</dt><dd>3.5</dd>", "Steps: model&#39;s own\n", "ugly &lt;b&gt;", "a.safetensors ×0.8", "<dt>Seed</dt><dd>7</dd>",
		"rev1 of #"+itoa(p.ID), imgs[0].File, "Seed: 7\n", "\nPrompt:\na fox\n\n in snow </div>")
	if strings.Contains(body, "infonow") {
		t.Error("differs from its own model")
	}

	if strings.Contains(body, "<dt>Steps</dt>") {
		t.Error("shows a line that tells nothing")
	}

	// Compared with the image shown.
	must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/generate"+q, url.Values{"asap": {"1"}, "preset": {"styled"}, "text": {"a fox\n\n in snow "}, "seeds": {"8"}, "size": {"512x512"}}), 200)
	drain(s)
	two, _ := st.Images(p.ID)
	if body := must(t, c.get(path+"?with="+itoa(two[0].ID)), 200, `<dt>Seed</dt><dd class="differs">7 <span class="infoshown">shown: 8</span></dd>`); strings.Count(body, "infoshown") != 1 {
		t.Error("more than the seed differs")
	}
	must(t, c.get(path+"?with=999"), 200)
	if _, err := st.DeleteImage(two[0].ID); err != nil {
		t.Fatal(err)
	}

	// The model was changed since: the image keeps its own.
	s.cfg().Presets["styled"] = config.Preset{Model: "qwen", Steps: 40}
	must(t, c.get(path), 200, `<dd>3.5 <span class="infonow">(styled now: model&#39;s own)`, "(styled now: 40)", "(styled now: none)")
	// A redraw tells where it is from.
	must(t, c.act("/images/"+itoa(imgs[0].ID)+"/again", url.Values{"size": {"1024x1024"}, "preset": {""}}), 204)
	drain(s)
	imgs, _ = st.Images(p.ID)
	from := "image #" + itoa(imgs[1].ID)
	must(t, c.get("/dlg/image/"+itoa(imgs[0].ID)+"/info"), 200, from+", strength 0.5", from+"</span></a>, strength 0.5",
		`href="/?folder=`+itoa(f.ID)+`&amp;image=`+itoa(imgs[1].ID)+`&amp;prompt=`+itoa(p.ID)+`"`, "/img/"+imgs[1].UUID+".thumb")
	// An edit of a copy: the link leads to the other prompt, until that image is gone.
	must(t, c.act("/images/"+itoa(imgs[0].ID)+"/edit"+q, url.Values{"folder": {itoa(f.ID)}}), 204)
	ps, _ := st.Prompts(f.ID)
	starts, _ := st.Sources(ps[len(ps)-1].Part)
	copied := "/sources/" + itoa(starts[0].ID) + "/info"
	must(t, c.get(copied), 200, "<dt>Copy of</dt>", `image=`+itoa(imgs[0].ID)+`&amp;prompt=`+itoa(p.ID)+`"`)
	if _, err := st.DeleteImage(imgs[0].ID); err != nil {
		t.Fatal(err)
	}
	if body := must(t, c.get(copied), 200, "<dt>Copy of</dt><dd>image #"+itoa(imgs[0].ID)+" (deleted), "); strings.Contains(body, "image="+itoa(imgs[0].ID)+"&") {
		t.Error("links to a deleted image")
	}
	delete(s.cfg().Presets, "styled")
	if body := must(t, c.get(path), 200, "styled (not in Settings any more)"); strings.Contains(body, "infonow") {
		t.Error("compares with a model that is gone")
	}
	must(t, c.get("/dlg/image/999/info"), 404)
}
