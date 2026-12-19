package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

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
		type m map[string]any
		var data []m
		for _, id := range models {
			kind := "image"
			if strings.Contains(id, "chat") {
				kind = "chat"
			}
			data = append(data, m{"id": id, "capabilities": []string{kind}, "bytes_on_disk": 5e9})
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

func TestFirstSetup(t *testing.T) {
	s, _, c := settingsServer(t)
	srv := modelServer(t, "", "x/pic", "x/chat")
	must(t, c.get("/"), 200, `hx-post="/settings/setup"`)

	gone := httptest.NewServer(nil)
	gone.Close()
	must(t, c.act("/settings/server", url.Values{"endpoint": {gone.URL}}), 200, "Nothing answers there")
	if len(s.cfg().Configs) != 0 {
		t.Error("models from nowhere")
	}
	must(t, c.act("/settings/server", url.Values{"endpoint": {"ftp://x"}}), 200, "is not an address")
	none := modelServer(t, "", "x/chat")
	must(t, c.act("/settings/server", url.Values{"endpoint": {none.URL}}), 200, "no image model yet", "mlx-serve pull")

	must(t, c.act("/settings/server", url.Values{"endpoint": {srv.URL}}), 200, "Ready.", "Connected: 2 models", "<b>pic</b>", `value="x/chat" selected`)
	if c := s.cfg(); c.Configs["pic"].Model != "x/pic" || c.Chat.Model != "x/chat" || c.DefaultName() != "pic" || s.mlx().Endpoint != srv.URL {
		t.Errorf("%+v", c)
	}
	if body := must(t, c.get("/"), 200); strings.Contains(body, "/settings/setup") {
		t.Error("asks again")
	}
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
	srv := modelServer(t, "", "x/pic", "x/chat")
	must(t, c.act("/settings/server", url.Values{"endpoint": {srv.URL}}), 200, "Ready.")
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := st.CreatePrompt(f.ID, "A cat.", "edit")
	q := "?folder=" + itoa(f.ID) + "&prompt=" + itoa(p.ID)

	must(t, c.get("/dlg/model"), 200, "New image model", `value="x/pic"`)
	must(t, c.get("/dlg/model/lora"), 200, `name="lora"`)
	form := func(old, name string, more ...string) url.Values {
		u := url.Values{"old": {old}, "name": {name}, "model": {"x/pic"}, "size": {"64x64"}, "lora": {"", "/l/a.safetensors"}, "scale": {"1", "0,5"}}
		for i := 0; i < len(more); i += 2 {
			u.Set(more[i], more[i+1])
		}
		return u
	}
	for what, u := range map[string]url.Values{
		"full path is needed": form("", "n", "lora", "a.safetensors", "scale", "1"),
		"already":             form("", "PIC"),
		"Steps must be":       form("", "n", "steps", "many"),
		"Guidance must be":    form("", "n", "guidance", "-1"),
		"write it as WxH":     form("", "n", "size", "big"),
		"Choose a model":      form("", "n", "model", ""),
		"1 to 64 characters":  form("", " "),
		"not there any more":  form("gone", "n"),
	} {
		must(t, c.act("/settings/model", u), 200, what, `name="old"`)
	}
	// Saved: the dialog and the model list under the editor.
	must(t, c.act("/settings/model"+q, form("", "styled", "guidance", "2,5", "steps", "8")), 200, "Saved styled.", "+ 1 LoRA", `hx-swap-oob="true"`, `<option value="styled">`)
	got := s.cfg().Configs["styled"]
	if got.Steps != 8 || *got.GuidanceScale != 2.5 || len(got.LoRAs) != 1 || got.LoRAs[0] != (config.LoRA{Path: "/l/a.safetensors", Scale: 0.5}) {
		t.Errorf("%+v", got)
	}

	// A rename is followed everywhere.
	if err := st.UpdateFolder(f.ID, "f", "styled"); err != nil {
		t.Fatal(err)
	}
	_ = st.SetPromptConfig(p.ID, "styled")
	if _, err := st.Enqueue(store.LanePriority, []store.NewJob{{PromptID: p.ID, Params: gen.Spec{VersionID: v.ID, ConfigName: "styled"}}}); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/settings/model"+q, form("styled", "anime")), 200, "Saved anime.", `value="anime" selected`)
	if fo, pr, n, err := st.ConfigUse("anime"); fo != 1 || pr != 1 || n != 1 || err != nil {
		t.Errorf("renamed: %d %d %d %v", fo, pr, n, err)
	}
	must(t, c.act("/settings/default", url.Values{"name": {"anime"}}), 200, "Saved.")
	must(t, c.act("/settings/model/delete", url.Values{"name": {"anime"}}), 200, "Images are waiting")
	if _, err := st.DB.Exec(`UPDATE jobs SET state = 'cancelled'`); err != nil {
		t.Fatal(err)
	}
	must(t, c.act("/settings/model/delete", url.Values{"name": {"anime"}}), 200, "This is the default")
	must(t, c.act("/settings/default", url.Values{"name": {"pic"}}), 200)
	must(t, c.get("/dlg/model/delete?name=anime"), 200, "1 folder and 1 prompt set it")
	must(t, c.act("/settings/model/delete", url.Values{"name": {"anime"}}), 200, "Deleted anime.")
	if name, _ := s.st.InheritedConfig(p.ID); name != "" || len(s.cfg().Configs) != 1 {
		t.Errorf("after the delete: %q %v", name, s.cfg().Configs)
	}
	// The default can be renamed too.
	must(t, c.act("/settings/model", form("pic", "main")), 200)
	if s.cfg().DefaultName() != "main" {
		t.Error(s.cfg().DefaultName())
	}
	must(t, c.act("/settings/chat", url.Values{"model": {""}}), 200, "Saved.")
	if s.cfg().Chat.Model != "" {
		t.Error("chat model stays")
	}
}
