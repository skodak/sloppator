package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/setup"
	"github.com/skodak/sloppator/go/internal/store"
)

// --demo fills an empty stash once, and only when there is a model for it.
func TestDemo(t *testing.T) {
	models := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer possum" {
			http.Error(w, `{"error":"no key"}`, http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"data":[%s]}`, models)
	}))
	defer srv.Close()
	stashDir = t.TempDir()
	defer func() { stashDir = "" }()
	var asked int
	defer func(line, hidden func(string) (string, error)) { askLine, askHidden = line, hidden }(askLine, askHidden)
	nobody := errors.New("no terminal")
	enter := func() error { return nobody }
	askLine = func(string) (string, error) { return "", enter() }
	askHidden = func(string) (string, error) { // the second one is right
		asked++
		return []string{"rat", " possum "}[min(asked, 2)-1], nil
	}
	jobs := func(want string) (n int) {
		t.Helper()
		if err := withStore(func(cfg *config.Config, st *store.Store) error {
			cfg, err := cfg.Update(func(c *config.Config) error { return c.SetEndpoint(srv.URL) })
			if err != nil {
				return err
			}
			if _, _, err = demo(cfg, st, true); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
				t.Errorf("%q: %v", want, err)
			}
			js, err := st.QueuedJobs()
			n = len(js)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := jobs(setup.ImageModel); n != 0 || folders(t) != 0 {
		t.Errorf("without a model: %d jobs", n)
	}
	enters := 0
	enter = func() error { // the first time nothing was downloaded yet
		if enters++; enters == 2 {
			models = `{"id":"` + setup.ImageModel + `","capabilities":["image"]}`
		}
		return nil
	}
	for range 2 { // the second time it is not empty
		if n := jobs(""); n != 83 || folders(t) != 2 {
			t.Errorf("%d jobs", n)
		}
	}
	if enters != 2 {
		t.Errorf("%d times Enter", enters)
	}
	if asked != 2 {
		t.Errorf("asked for the key %d times", asked)
	}
	// Nothing there, then the user starts it.
	cfg, _, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	if cfg, err = cfg.Update(func(c *config.Config) error { return errors.Join(c.SetEndpoint(down.URL), c.SetAPIKey("possum")) }); err != nil {
		t.Fatal(err)
	}
	enters, enter = 0, func() error {
		if enters++; enters == 2 {
			cfg.Endpoint = srv.URL
		}
		return nil
	}
	if _, info, err := demoServer(cfg); err != nil || enters != 2 || len(info.Models) != 1 {
		t.Error(info, enters, err)
	}
	if err := run([]string{"--demo=x"}); err == nil {
		t.Error("a value")
	}
}

// It has a stash of its own, which begins with the settings of the usual one.
func TestDemoStash(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	defer func() { systemRoot, stashDir = "/", "" }()
	systemRoot = root
	put := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(dir, config string) {
		t.Helper()
		got, err := demoStash("demo")
		if err != nil || got != dir {
			t.Errorf("%s, not %s: %v", got, dir, err)
		}
		if b, _ := os.ReadFile(filepath.Join(got, "config.json")); string(b) != config {
			t.Errorf("%s has %q, not %q", got, b, config)
		}
	}
	dir := filepath.Join(home, ".sloppator-demo")
	check(dir, "")
	put(filepath.Join(home, ".sloppator", "config.json"), "one")
	put(filepath.Join(home, ".sloppator", "password"), "hash")
	check(dir, "one")
	if b, _ := os.ReadFile(filepath.Join(dir, "password")); string(b) != "hash" {
		t.Errorf("password %q", b)
	}
	put(filepath.Join(home, ".sloppator", "config.json"), "two")
	check(dir, "one") // its own from now on

	put(filepath.Join(root, ".vz-init"), "")
	put(filepath.Join(root, "workspace", "x"), "")
	check(filepath.Join(root, "workspace", "sloppator-demo"), "two")
}

// Only the demos go, after a yes and not while one is running.
func TestDemoRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	defer func(f func(string) (string, error)) { askLine, stashDir = f, "" }(askLine)
	answer, asked := "", 0
	askLine = func(string) (string, error) { asked++; return answer, nil }
	there := func(name string) bool {
		_, err := os.Stat(filepath.Join(home, name, "config.json"))
		return err == nil
	}
	remove := func(want bool) {
		t.Helper()
		stashDir = ""
		if err := run([]string{"--demo-remove"}); err != nil {
			t.Fatal(err)
		}
		if there(".sloppator-demo") != want || there(".sloppator-demo-big") != want || !there(".sloppator") {
			t.Error("the wrong ones are there")
		}
	}
	for _, name := range []string{".sloppator", ".sloppator-demo", ".sloppator-demo-big"} {
		if _, _, err := config.Load(filepath.Join(home, name)); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(filepath.Join(home, ".sloppator-demo"))
	if err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--demo-remove"}); err == nil || !strings.Contains(err.Error(), "still running") || asked != 0 {
		t.Error("while it runs:", err)
	}
	st.Close()
	remove(true) // just Enter
	answer = "no"
	remove(true)
	for _, args := range [][]string{{"--demo-remove", "--stash=" + filepath.Join(home, ".sloppator")}, {"--demo-remove", "--web"}, {"--demo-remove=x"}, {"--demo-remove", "x"}} {
		if err := run(args); err == nil {
			t.Error(args)
		}
	}
	answer = "Yes"
	remove(false)
	asked = 0
	remove(false)
	if asked != 0 {
		t.Error("asked for nothing")
	}
}
