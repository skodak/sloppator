package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

func TestSandbox(t *testing.T) {
	root := t.TempDir()
	defer func() { systemRoot, stashDir = "/", "" }()
	systemRoot = root
	write := func(name, text string) {
		t.Helper()
		f := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first := func(args ...string) *config.Config {
		t.Helper()
		dir := t.TempDir()
		if err := run(append([]string{"--stash=" + dir}, args...)); err != nil {
			t.Fatal(err)
		}
		c, _, err := config.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	const head = "Iface\tDestination\tGateway\tFlags\n"
	write("proc/net/route", head+"eth0\t0040A8C0\t00000000\t0001\neth0\t00000000\t0140A8C0\t0003\n")
	if c := first("--password=x"); c.Endpoint != config.DefaultEndpoint || c.Web.Listen != config.DefaultListen {
		t.Errorf("any other Linux: %s %s", c.Endpoint, c.Web.Listen)
	}
	write(".vz-init", "#!/bin/sh\n")
	if c := first("--password=x"); c.Endpoint != "http://192.168.64.1:11234" || c.Web.Listen != "0.0.0.0:8090" {
		t.Errorf("sandbox: %s %s", c.Endpoint, c.Web.Listen)
	}
	if c := first("--endpoint=10.0.0.9", "--listen=127.0.0.1", "--api-key=k"); c.Endpoint != "http://10.0.0.9:11234" ||
		c.Web.Listen != config.DefaultListen || c.APIKey != "k" {
		t.Errorf("what is given wins: %+v", c)
	}

	// An existing stash stays as it is.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"endpoint":"http://mac.local:1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--stash=" + dir, "--hosts=a.local"}); err != nil {
		t.Fatal(err)
	}
	if c, _, err := config.Load(dir); err != nil || !strings.HasSuffix(c.Endpoint, "local:1") || c.Web.Listen != config.DefaultListen {
		t.Errorf("%+v %v", c, err)
	}

	// The default stash: on the Mac, unless there is one in the home folder already.
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	stashDir = ""
	is := func(want string) {
		t.Helper()
		if d, err := home(); d != want || err != nil {
			t.Errorf("%s, not %s: %v", d, want, err)
		}
	}
	usual := filepath.Join(userHome, ".sloppator")
	is(usual) // no workspace
	write("workspace/a", "")
	is(filepath.Join(root, "workspace", "sloppator-stash"))
	if err := run([]string{"--password=x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "workspace", "sloppator-stash", "config.json")); err != nil {
		t.Error(err)
	}
	if err := os.MkdirAll(usual, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(usual, "config.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	is(usual)

	write("proc/net/route", head)
	if c := first("--password=x"); c.Endpoint != config.DefaultEndpoint {
		t.Errorf("no network: %s", c.Endpoint)
	}
}

// A damaged database is told about and left alone.
func TestCheckStart(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddExample(); err != nil {
		t.Fatal(err)
	}
	if err := checkStart(st); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "database.sqlite")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(b, []byte("brushtail")) &^ 4095 // the page of that text
	if at <= 0 {
		t.Fatal("no text in the database")
	}
	for i := at; i < at+64; i++ {
		b[i] ^= 0x5a
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err = store.Open(dir); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := checkStart(st); err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("not noticed: %v", err)
	}
}
