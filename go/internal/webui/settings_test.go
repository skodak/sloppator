package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

// modelServer answers /v1/models like mlx-serve.
func modelServer(t *testing.T, key string, models ...string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key != "" && r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/loras" { // mlx-serve has no list of LoRAs
			http.NotFound(w, r)
			return
		}
		type m map[string]any
		var data []m
		for _, id := range models {
			kind := "image"
			if strings.Contains(id, "chat") {
				kind = "chat"
			}
			kinds := []string{kind}
			if strings.Contains(id, "voice") {
				kinds = []string{"audio", "speech"}
			}
			if strings.Contains(id, "eyes") {
				kinds = append(kinds, "vision")
			}
			if strings.Contains(id, "vector") {
				kinds = []string{"embedding"}
			}
			data = append(data, m{"id": id, "capabilities": kinds, "bytes_on_disk": 5e9, "loaded": !strings.Contains(id, "cold")})
		}
		_ = json.NewEncoder(w).Encode(m{"data": data, "machine": m{"total_mib": 24576}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func settingsServer(t *testing.T) (*Server, *store.Store, *client) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	otherParts(t, st)
	t.Cleanup(func() { st.Close() })
	cfg, _, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Web.Listen = "" // the test client knows the cookies without a port
	pw := dir + "/password"
	if err := SetPassword(pw, "secret"); err != nil {
		t.Fatal(err)
	}
	s := New(cfg, st, "test", pw)
	c := newClient(t, s.Handler())
	c.login(t)
	return s, st, c
}

// A model downloaded while mlx-serve runs shows without a restart of it.
func TestRescan(t *testing.T) {
	s, _, c := settingsServer(t)
	can, added := false, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + r.URL.Path {
		case "GET/v1/models":
			if added {
				w.Write([]byte(`{"data":[{"id":"x/new","capabilities":["image"]}]}`))
			} else {
				w.Write([]byte(`{"data":[]}`))
			}
		case "POST/v1/models/rescan":
			if !can {
				http.NotFound(w, r)
				return
			}
			added = true
			w.Write([]byte(`{"added":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	must(t, c.act("/settings/server", url.Values{"endpoint": {srv.URL}}), 200, "no image model yet", "Restart mlx-serve")
	can = true
	must(t, c.act("/settings/server", url.Values{"endpoint": {srv.URL}}), 200, "x/new", "Ready.")
	if len(s.cfg().Presets) != 1 {
		t.Errorf("%+v", s.cfg().Presets)
	}
}

func TestFirstSetup(t *testing.T) {
	s, _, c := settingsServer(t)
	srv := modelServer(t, "", "x/pic", "x/chat")
	if rec := c.get("/"); rec.Code != 303 || rec.Header().Get("Location") != "/?settings=server" {
		t.Errorf("first visit: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	must(t, c.get("/?settings=server"), 200, "mlx-serve") // asks the usual address, perhaps in vain

	gone := httptest.NewServer(nil)
	gone.Close()
	must(t, c.act("/settings/server", url.Values{"endpoint": {gone.URL}}), 200, "Nothing answers there")
	if len(s.cfg().Presets) != 0 {
		t.Error("models from nowhere")
	}
	must(t, c.act("/settings/server", url.Values{"endpoint": {"ftp://x"}}), 200, "is not an address")
	none := modelServer(t, "", "x/chat")
	must(t, c.act("/settings/server", url.Values{"endpoint": {none.URL}}), 200, "no image model yet", "mlx-serve pull")

	must(t, c.act("/settings/server", url.Values{"endpoint": {srv.URL}}), 200, "Ready.", "Connected: 2 models", `<b>pic <span class="isdef"`, `id="setlist" hx-swap-oob="true"`)
	must(t, c.get("/?settings=server"), 200, `value="x/chat" selected`)
	if c := s.cfg(); c.Presets["pic"].Model != "x/pic" || c.Chat.Model != "x/chat" || c.DefaultName(config.Image) != "pic" || s.mlx().Endpoint != srv.URL {
		t.Errorf("%+v", c)
	}
	if body := must(t, c.get("/?settings=server"), 200, "Connected"); strings.Contains(body, "/settings/setup") {
		t.Error("asks again")
	}
	// Anything else in the URL falls back to the first page.
	must(t, c.get("/?settings=nonsense"), 200, "<h2>LLM API endpoint</h2>")
	must(t, c.get("/?settings=preset&preset=gone"), 200, "<h2>LLM API endpoint</h2>")
	must(t, c.get("/?settings=general"), 200, "data-ads", `hx-swap="none" checked`, `class="ad" hidden`)
	must(t, c.act("/settings/ads", url.Values{}), 204)
	if !s.cfg().HideAds {
		t.Error("ads stay on")
	}
	if body := must(t, c.get("/?settings=general"), 200, `class="ad" data-off hidden`); strings.Contains(body, `hx-swap="none" checked`) {
		t.Error("the box of the ads is still ticked")
	}
	must(t, c.act("/settings/ads", url.Values{"show": {"1"}}), 204)
	must(t, c.get("/"), 200, `class="ad" hidden`)
	must(t, c.get("/"), 200)
}

func TestAPIKeyStaysWithItsServer(t *testing.T) {
	s, _, c := settingsServer(t)
	a, b := modelServer(t, "k1", "x/pic"), modelServer(t, "", "x/pic")
	must(t, c.act("/settings/server", url.Values{"endpoint": {a.URL}}), 200, "wants an API key")
	must(t, c.act("/settings/server", url.Values{"endpoint": {a.URL}, "api_key": {"k1"}}), 200, "Connected")
	if body := must(t, c.act("/settings/server", url.Values{"endpoint": {a.URL}}), 200, "Connected"); strings.Contains(body, "k1") {
		t.Error("the page shows the key")
	}
	must(t, c.act("/settings/server", url.Values{"endpoint": {b.URL}}), 200, "Connected")
	if s.cfg().APIKey != "" {
		t.Error("another server gets the key")
	}
}

func TestImageModels(t *testing.T) {
	s, st, c := settingsServer(t)
	srv := modelServer(t, "", "x/pic", "x/chat", "x/voice", "x/vector")
	must(t, c.act("/settings/server", url.Values{"endpoint": {srv.URL}}), 200, "Ready.")
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "A cat.")
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)

	// Adding: a model in use needs a name, a copy too, another one does not.
	must(t, c.get("/?settings=server"), 200, "x/pic (5.0 GB)", `href="/?preset=pic&amp;settings=preset"`, "+ Use</button>", `value="x/chat" selected`, `href="https://github.com/ddalcu/mlx-serve"`, "Speech models", "Other types of models", "<small>embedding</small>")
	must(t, c.get("/dlg/preset/new"), 400)
	must(t, c.act("/settings/preset/new", url.Values{"model": {"x/pic"}}), 200, "in use already", `value="pic 2"`)
	must(t, c.act("/settings/preset/new", url.Values{"model": {"x/pic"}, "name": {"PIC"}}), 200, "named pic already")
	to := func(want string, v url.Values) {
		t.Helper()
		if rec := c.act("/settings/preset/new", v); rec.Code != 204 || rec.Header().Get("HX-Redirect") != "/?preset="+want+"&settings=preset" {
			t.Errorf("%v: %d %q %s", v, rec.Code, rec.Header().Get("HX-Redirect"), rec.Body)
		}
	}
	to("other", url.Values{"model": {"y/other"}})
	to("my+pic", url.Values{"model": {"x/pic"}, "name": {"my pic"}})
	must(t, c.get("/?preset=my+pic&settings=preset"), 200, "Image model preset: my pic", `class="ismissing"`)
	must(t, c.get("/?preset=other&settings=preset"), 200, "Image model preset: other", "y/other (not on the server)")
	to("styled", url.Values{"copy": {"other"}, "name": {"styled"}})
	if g := s.cfg().Presets["styled"]; g.Model != "y/other" {
		t.Errorf("%+v", g)
	}
	must(t, c.get("/dlg/preset/lora"), 200, `name="lora"`)
	form := func(old, name string, more ...string) url.Values {
		u := url.Values{"old": {old}, "name": {name}, "model": {"x/pic"}, "lora": {"", "/l/a.safetensors"}, "scale": {"1", "0,5"}}
		for i := 0; i < len(more); i += 2 {
			u.Set(more[i], more[i+1])
		}
		return u
	}
	for what, u := range map[string]url.Values{
		"full path is needed": form("styled", "n", "lora", "a.safetensors", "scale", "1"),
		"already":             form("styled", "PIC"),
		"Steps must be":       form("styled", "n", "steps", "many"),
		"Guidance must be":    form("styled", "n", "guidance", "-1"),
		"Choose a model":      form("styled", "n", "model", ""),
		"1 to 64 characters":  form("styled", " "),
		"not there any more":  form("gone", "n"),
	} {
		must(t, c.act("/settings/preset", u), 200, what)
	}
	must(t, c.act("/settings/preset", form("styled", "styled", "guidance", "2,5", "steps", "8")), 200, "Saved.", "<small>1 LoRA</small>", `hx-swap-oob="true"`)
	got := s.cfg().Presets["styled"]
	if got.Steps != 8 || *got.GuidanceScale != 2.5 || len(got.LoRAs) != 1 || got.LoRAs[0] != (config.LoRA{Path: "/l/a.safetensors", Scale: 0.5}) {
		t.Errorf("%+v", got)
	}

	// Optional ones and notes; as many as wanted, but not used at once, and none twice.
	many := form("styled", "styled", "guidance", "2,5", "steps", "8")
	many["lora"], many["scale"], many["luse"], many["note"] = nil, nil, nil, nil
	for i := range 10 {
		many.Add("lora", "/l/"+itoa(int64(i))+".safetensors")
		many.Add("scale", "1")
		many.Add("luse", "on")
		many.Add("note", " trigger: xyz ")
	}
	must(t, c.act("/settings/preset", many), 200, "At most 8 LoRAs can be on")
	many["luse"][3], many["luse"][4] = "optional", "optional"
	must(t, c.act("/settings/preset", many), 200, "Saved.", `<option value="optional" selected>`, `name="note" value="trigger: xyz"`)
	if got := s.cfg().Presets["styled"]; len(got.LoRAs) != 10 || len(got.Used()) != 8 || got.LoRAs[3] != (config.LoRA{Path: "/l/3.safetensors", Scale: 1, Optional: true, Note: "trigger: xyz"}) {
		t.Errorf("%+v", got)
	}
	many["lora"][3] = many["lora"][4]
	must(t, c.act("/settings/preset", many), 200, "is there twice")
	must(t, c.act("/settings/preset", form("styled", "styled", "guidance", "2,5", "steps", "8")), 200, "Saved.")

	// "Save as model preset" under the editor: the list there gets it, nothing else moves.
	rec := c.act("/settings/preset/new"+q, url.Values{"copy": {"styled"}, "name": {"strong"}, "steps": {"12"}, "lora": {"/l/a.safetensors"}, "scale": {"0.9"}})
	must(t, rec, 200, `<option value="strong">`, `hx-swap-oob="true"`, `<div class="advmodel">Model <span>`)
	if g := s.cfg().Presets["strong"]; g.Steps != 12 || g.LoRAs[0].Scale != 0.9 || *g.GuidanceScale != 2.5 || !strings.Contains(rec.Header().Get("HX-Trigger-After-Settle"), "mig:dlgclose") {
		t.Errorf("%+v", g)
	}
	must(t, c.get("/dlg/preset/new?copy=styled&steps=12&lora=/l/a.safetensors&scale=0.9"), 200, `value="styled copy"`, `name="steps" value="12"`, `name="scale" value="0.9"`)

	// A rename is followed everywhere.
	if err := st.UpdateFolder(f.ID, "f", map[string]string{"image": "styled"}); err != nil {
		t.Fatal(err)
	}
	_ = st.SetPromptPreset(p.ID, "styled")
	if _, err := st.Enqueue(store.LanePriority, []store.NewJob{{PromptID: p.ID, Params: gen.Spec{RevisionID: v.ID, PresetName: "styled"}}}); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/settings/preset"+q, form("styled", "anime")), 200, "Saved.", "Image model preset: anime")
	if fo, pr, n, err := st.PresetUse("anime"); fo != 1 || pr != 1 || n != 1 || err != nil {
		t.Errorf("renamed: %d %d %d %v", fo, pr, n, err)
	}
	must(t, c.act("/settings/default", url.Values{"name": {"anime"}}), 200, "This is the default now.")
	must(t, c.act("/settings/preset/delete", url.Values{"name": {"anime"}}), 200, "Images are waiting")
	if _, err := st.DB.Exec(`UPDATE jobs SET state = 'cancelled'`); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/settings/preset/delete", url.Values{"name": {"anime"}}), 200, "This is the default")
	must(t, c.act("/settings/default", url.Values{"name": {"pic"}}), 200)
	must(t, c.get("/dlg/preset/delete?name=anime"), 200, "1 folder and 1 prompt set it")
	must(t, c.act("/settings/preset/delete", url.Values{"name": {"anime"}}), 204)
	if name, _ := s.st.InheritedPreset(p.ID); name != "" || s.cfg().Presets["anime"].Model != "" {
		t.Errorf("after the delete: %q %v", name, s.cfg().Presets)
	}
	// The default can be renamed too.
	must(t, c.act("/settings/preset", form("pic", "main")), 200)
	if s.cfg().DefaultName(config.Image) != "main" {
		t.Error(s.cfg().DefaultName(config.Image))
	}
	must(t, c.act("/settings/chat?settings=server", url.Values{"model": {""}}), 200, "Saved.", `id="setstatus" class="setstatus" hx-swap-oob="true"`)
	if s.cfg().Chat.Model != "" {
		t.Error("chat model stays")
	}
}

// A page never waits for the server: it comes at once and asks from the browser.
func TestSettingsDoNotWait(t *testing.T) {
	s, _, c := settingsServer(t)
	srv := modelServer(t, "", "x/pic", "x/chat")
	if err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error { n.Endpoint = srv.URL; return nil })
	}); err != nil {
		t.Fatal(err)
	}
	asks := `hx-post="/settings/check"`
	if body := must(t, c.get("/?settings=server"), 200, asks, "Connecting…", `name="endpoint"`); strings.Contains(body, "x/pic") {
		t.Error("the page waited for the models")
	}
	// The answer brings the parts, not the address, and chooses the first models.
	body := must(t, c.act("/settings/check?settings=server", nil), 200, `id="setlist" hx-swap-oob="true"`, `id="setstatus" class="setstatus" hx-swap-oob="true"`, "Ready.", "x/pic")
	if strings.Contains(body, `name="endpoint"`) || strings.Contains(body, asks) {
		t.Errorf("more than the parts: %s", body)
	}
	if body := must(t, c.get("/?settings=server"), 200, "Connected"); strings.Contains(body, asks) {
		t.Error("asks again at once")
	}
	s.models.at = s.models.at.Add(-time.Minute)
	must(t, c.get("/?settings=preset&preset=pic"), 200, asks, `value="x/pic" selected`)
	must(t, c.act("/settings/check?settings=preset&preset=pic", nil), 200, `hx-swap-oob="true"><option`)
	srv.Close()
	must(t, c.act("/settings/check?settings=requests", nil), 200, "not connected")
	must(t, c.get("/?settings=server"), 200, asks) // a failure is asked again each time
}

func TestShowBuiltinRequests(t *testing.T) {
	s, _, c := settingsServer(t)
	for _, show := range []string{"", "1"} {
		must(t, c.act("/settings/builtin", url.Values{"show": {show}}), 204)
		saved, _, err := config.Load(s.st.Dir)
		if err != nil || saved.HideBuiltin != (show == "") || s.cfg().HideBuiltin != (show == "") {
			t.Errorf("show %q: saved %v, in use %v, %v", show, saved.HideBuiltin, s.cfg().HideBuiltin, err)
		}
		if body := must(t, c.get("/?settings=requests"), 200, "Show built-in requests"); strings.Contains(body, `hx-swap="none" checked`) != (show == "1") {
			t.Errorf("show %q: the box is wrong", show)
		}
	}
}

func TestChatSettings(t *testing.T) {
	s, _, c := settingsServer(t)
	save := func(model, temperature, thinking string, want ...string) config.Chat {
		t.Helper()
		must(t, c.act("/settings/chat?settings=server", url.Values{"model": {model}, "temperature": {temperature}, "thinking": {thinking}}), 200, want...)
		saved, _, err := config.Load(s.st.Dir)
		if err != nil || saved.Chat.Model != s.cfg().Chat.Model || saved.Chat.Thinking != s.cfg().Chat.Thinking {
			t.Errorf("saved %+v, in use %+v, %v", saved.Chat, s.cfg().Chat, err)
		}
		return saved.Chat
	}
	if g := save("x/chat", "0,3", "1", "Saved."); g.Temperature == nil || *g.Temperature != 0.3 || !g.Thinking {
		t.Errorf("%+v", g)
	}
	for _, bad := range []string{"warm", "-1", "2.1", "NaN"} {
		if g := save("x/chat", bad, "1", "Temperature must be a number from 0 to 2"); g.Temperature == nil || *g.Temperature != 0.3 {
			t.Errorf("%s: %+v", bad, g)
		}
	}
	// Without a model the settings stay; 0 is not the same as empty.
	if g := save("", "0", "1", "Saved."); g.Temperature == nil || *g.Temperature != 0 || !g.Thinking {
		t.Errorf("%+v", g)
	}
	if g := save("", "", "", "Saved."); g != (config.Chat{}) {
		t.Errorf("%+v", g)
	}
}

func TestChatSees(t *testing.T) {
	_, _, c := settingsServer(t)
	srv := modelServer(t, "", "x/pic", "x/chat", "x/chat-eyes", "x/chat-cold")
	must(t, c.act("/settings/server", url.Values{"endpoint": {srv.URL}}), 200, "x/chat (5.0 GB)</option>", "x/chat-eyes (5.0 GB), image-to-text</option>")
	const blind = "This one cannot see images"
	must(t, c.act("/settings/chat?settings=server", url.Values{"model": {"x/chat"}}), 200, blind)
	for _, model := range []string{"x/chat-eyes", "x/chat-cold", ""} {
		if body := must(t, c.act("/settings/chat?settings=server", url.Values{"model": {model}}), 200, "Saved."); strings.Contains(body, blind) {
			t.Errorf("%q is said to be blind", model)
		}
	}
}

// The program carries the licenses: it is passed around without the other files.
func TestAbout(t *testing.T) {
	_, _, c := settingsServer(t)
	must(t, c.get("/?settings=about"), 200, "About Sloppator", "Permission is hereby granted", "github.com/skodak/sloppator", "/static/NOTICE.txt")
	for _, name := range []string{"LICENSE", "NOTICE"} {
		want, err := os.ReadFile("../../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		rec := c.get("/static/" + name + ".txt")
		if rec.Code != 200 || rec.Body.String() != string(want) || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
			t.Errorf("%s differs from static/%s.txt: copy it there", name, name)
		}
	}
}

// Diagnostics: the saved server's answer to /v1/models, indented, with its key.
func TestModelsRaw(t *testing.T) {
	_, _, c := settingsServer(t)
	a := modelServer(t, "k1", "x/pic")
	must(t, c.act("/settings/server", url.Values{"endpoint": {a.URL}, "api_key": {"k1"}}), 200, "Connected")
	must(t, c.get("/?settings=server"), 200, `hx-get="/dlg/models-raw"`, "Diagnostics…")
	body := must(t, c.get("/dlg/models-raw"), 200, "GET "+a.URL+"/v1/models", "200 OK", "\n  &#34;data&#34;: [", "&#34;total_mib&#34;: 24576")
	if strings.Contains(body, "k1") {
		t.Error("shows the key")
	}
	// Something else than JSON shows as it came; a server that is not there says so.
	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "<b>broken</b>", http.StatusBadGateway)
	}))
	defer odd.Close()
	must(t, c.act("/settings/server", url.Values{"endpoint": {odd.URL}}), 200)
	must(t, c.get("/dlg/models-raw"), 200, "502 Bad Gateway", "&lt;b&gt;broken&lt;/b&gt;")
	odd.Close()
	must(t, c.get("/dlg/models-raw"), 200, `class="err"`)
}

// A server that names LoRAs (mpd-llm): its page lists them, a model preset's fields
// suggest them, those that fit it first.
func TestServerLoRAs(t *testing.T) {
	s, _, c := settingsServer(t)
	models := modelServer(t, "", "x/pic")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/loras" {
			models.Config.Handler.ServeHTTP(w, r)
			return
		}
		w.Write([]byte(`{"object":"list","data":[
			{"id":"flux/watercolor","object":"lora","models":["x/flux"],"scale":0.8,"scale_range":[0.6,1],"trigger_words":["wtrclr"]},
			{"id":"krea/<grain>","object":"lora"},
			{"id":"qwen/bright","object":"lora","models":["x/pic"],"scale":0.7}]}`))
	}))
	defer srv.Close()
	must(t, c.act("/settings/server", url.Values{"endpoint": {srv.URL}}), 200)
	if err := s.saveConfig(func(cf *config.Config) (*config.Config, error) {
		return cf.Update(func(n *config.Config) error {
			p := n.Presets["pic"]
			p.LoRAs = []config.LoRA{{Path: "qwen/bright", Scale: 0.7}}
			n.Presets["pic"] = p
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/?settings=server"), 200, "<h3>LoRAs</h3>", "flux/watercolor", "for x/flux; strength 0.8; works from 0.6 to 1; trigger words: wtrclr",
		"krea/&lt;grain&gt;", "fits: not said", `title="Open the settings of pic">pic</a>`)
	body := must(t, c.get("/?settings=preset&preset=pic"), 200, `list="loranames"`,
		`<option value="qwen/bright" data-scale="0.7" data-fit="yes">fits this model</option>`,
		`<option value="flux/watercolor" data-scale="0.8" data-note="Trigger words: wtrclr" data-hint="works from 0.6 to 1; trigger words: wtrclr" data-fit="no"></option>`)
	if a, b, k, o := strings.Index(body, `"qwen/bright"`), strings.Index(body, `"flux/watercolor"`), strings.Index(body, `"krea/&lt;grain&gt;"`), strings.Index(body, `id="loraothers"`); !(a < k && k < o && o < b) {
		t.Errorf("order: fits %d, not known %d, list of others %d, others %d", a, k, o, b)
	}
	// Another model preset of the same model has what this one has already, with its strength and note.
	if err := s.saveConfig(func(cf *config.Config) (*config.Config, error) {
		return cf.Update(func(n *config.Config) error {
			n.Presets["pic 2"] = config.Preset{Model: "x/pic", LoRAs: []config.LoRA{{Path: "/l/mine.safetensors", Scale: 0.4, Optional: true, Note: "softer <skin>"}, {Path: "qwen/bright", Scale: 0.5}}}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/?settings=preset&preset=pic"), 200, `<option value="/l/mine.safetensors" data-use="0.4" data-note="softer &lt;skin&gt;">in pic 2</option>`,
		`<option value="qwen/bright" data-use="0.5" data-scale="0.7" data-fit="yes">in pic 2</option>`)
	if body := must(t, c.get("/dlg/preset/loranames?old=pic&model=x/flux"), 200, `<option value="flux/watercolor" data-scale="0.8"`); strings.Contains(body, "mine.safetensors") {
		t.Error("suggests the LoRAs of another model")
	}
	// Plain mlx-serve: nothing of it.
	must(t, c.act("/settings/server", url.Values{"endpoint": {models.URL}}), 200)
	if body := must(t, c.get("/?settings=server"), 200); strings.Contains(body, "<h3>LoRAs</h3>") {
		t.Error("LoRAs of a server without a list")
	}
}

// Model presets are listed by what they make, empty lists are left out, and only those for
// images can be chosen for images.
func TestPresetLists(t *testing.T) {
	s, st, c := settingsServer(t)
	f, _ := st.CreateFolder(0, "films")
	if err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error {
			n.Presets = map[string]config.Preset{"pic": {Model: "x/pic"}, "clip": {Model: "x/clip", Media: config.Video}, "reel": {Model: "x/clip", Media: config.Video}}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	body := must(t, c.get("/?settings=preset&preset=reel"), 200, "<h3>Image model presets</h3>", "<h3>Video model presets</h3>", "Video model preset: reel")
	if strings.Contains(body, "Audio") {
		t.Error("an empty list is shown")
	}
	if body := must(t, c.get("/folders/"+itoa(f.ID)+"/settings"), 200, "Videos: model preset", `name="preset_video" value="reel"`); strings.Contains(body, "Images:") {
		t.Error("a choice of one")
	}
	// The same for a folder: videos get theirs, also those of the folders inside, and what was not offered stays.
	in, _ := st.CreateFolder(f.ID, "shorts")
	if err := st.UpdateFolder(f.ID, "films", map[string]string{"music": "gone"}); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/folders", url.Values{"id": {itoa(f.ID)}, "name": {"films"}, "preset_video": {"reel"}}), 204)
	must(t, c.get("/folders/"+itoa(in.ID)+"/settings"), 200, "Same as folder films (reel)")
	must(t, c.get("/folders/"+itoa(f.ID)+"/settings"), 200, `value="reel" checked`, "Music: model preset")
	p, _ := st.CreatePromptFor(in.ID, store.MediaVideo)
	if name, err := s.effectivePreset(p); err != nil || name != "reel" {
		t.Error(name, err)
	}
	must(t, c.get("/?tree"), 200, `data-preset-video="reel"`, "Videos: reel")
	if g, _ := st.Folder(f.ID); g.Presets["music"] != "gone" || len(g.Presets) != 2 {
		t.Errorf("%+v", g)
	}
	must(t, c.act("/folders", url.Values{"id": {itoa(f.ID)}, "name": {"films"}, "preset_video": {""}, "preset_music": {""}}), 204)
	if g, _ := st.Folder(f.ID); len(g.Presets) != 0 {
		t.Errorf("%+v", g)
	}
	// Each list has its default, and a saved one stays what it is.
	must(t, c.act("/settings/default", url.Values{"name": {"reel"}}), 200)
	must(t, c.act("/settings/preset", url.Values{"old": {"reel"}, "name": {"film"}, "model": {"x/clip"}, "steps": {"9"}}), 200, "Video model preset: film")
	if n := s.cfg(); n.DefaultName(config.Video) != "film" || n.DefaultName(config.Image) != "pic" || n.Presets["film"].Media != config.Video {
		t.Errorf("%+v", n)
	}
}
