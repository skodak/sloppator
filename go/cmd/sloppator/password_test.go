package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/webui"
)

func TestSetPassword(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	file := filepath.Join(dir, "password")
	defer func(f func(string) (string, error)) { askHidden, stashDir = f, "" }(askHidden)
	var answers []string
	askHidden = func(string) (string, error) {
		if len(answers) == 0 {
			return "", errors.New("asked once too often")
		}
		a := answers[0]
		answers = answers[1:]
		return a, nil
	}
	set := func(arg string, typed ...string) {
		t.Helper()
		answers = typed
		if err := run([]string{"--stash=" + dir, arg}); err != nil || len(answers) != 0 {
			t.Fatal(arg, err, answers)
		}
	}
	has := func(pw string) {
		t.Helper()
		if !webui.IsPassword(file, pw) {
			t.Errorf("the password is not %q", pw)
		}
	}
	set("--password=one=1")
	has("one=1")
	set("--password", "two", "tow", " two ", " two ")
	has(" two ")
	set("--password=", "three", "three") // an empty variable in a script removes nothing
	has("three")
	set("--password", "")
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Error("the password is still there", err)
	}
	set("--password", "") // none to remove

	// The others, by value and asked for, and all at once.
	load := func() *config.Config {
		t.Helper()
		c, _, err := config.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	defer func(f func(string) (string, error)) { askLine = f }(askLine)
	line := ""
	askLine = func(string) (string, error) { return line, nil }
	set("--listen=0.0.0.0")
	if l := load().Web.Listen; l != "0.0.0.0:8090" {
		t.Error(l)
	}
	set("--listen")
	line = "a.local b.local"
	set("--hosts")
	if c := load(); c.Web.Listen != config.DefaultListen || strings.Join(c.Web.Hosts, ",") != "a.local,b.local" {
		t.Errorf("%+v", c.Web)
	}
	if err := run([]string{"--stash=" + dir, "--listen=127.0.0.1:77", "--hosts=c.local", "--password=all"}); err != nil {
		t.Fatal(err)
	}
	has("all")
	if c := load(); c.Web.Listen != "127.0.0.1:77" || strings.Join(c.Web.Hosts, ",") != "c.local" {
		t.Errorf("%+v", c.Web)
	}

	set("--endpoint=10.0.0.2")
	set("--api-key", "sesame")
	if c := load(); c.Endpoint != "http://10.0.0.2:11234" || c.APIKey != "sesame" {
		t.Errorf("%s %q", c.Endpoint, c.APIKey)
	}
	set("--api-key")                        // not asked again
	set("--endpoint=http://10.0.0.2:11234") // the same one keeps the key
	if c := load(); c.APIKey != "sesame" {
		t.Error("the key is gone")
	}
	line = ""
	set("--endpoint")
	if c := load(); c.Endpoint != config.DefaultEndpoint || c.APIKey != "" {
		t.Errorf("%s %q", c.Endpoint, c.APIKey)
	}
	for range 20 { // the order of the options does not matter
		if err := run([]string{"--stash=" + dir, "--api-key=k", "--endpoint=mac.local"}); err != nil {
			t.Fatal(err)
		}
		if c := load(); c.APIKey != "k" {
			t.Fatal("another address took the key given with it")
		}
		set("--endpoint=127.0.0.1")
	}

	for args, want := range map[string]string{"--web=secret": "--password", "--password x": "after =", "--listen 0.0.0.0": "after =",
		"--listen=:1": "--listen:", "--hosts=http://a": "--hosts:", "--web --host=0.0.0.0": "--listen", "--endpoint=ftp://a": "--endpoint:", "--web --doctor": "does not go"} {
		err := run(append([]string{"--stash=" + dir}, strings.Fields(args)...))
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", args, err)
		}
	}
}
