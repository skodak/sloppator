// Command sloppator runs the web UI, which makes images through mlx-serve and records them.
//
//	sloppator --demo | --demo-big | --demo-remove
//	sloppator --doctor
//	sloppator --backup=FILE.tgz
//	sloppator [--web] [--password[=NEW]] [--listen[=ADDR[:PORT]]] [--hosts[=NAME,NAME]]
//
// Each takes --stash=DIR, the folder of the config, database and images.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/setup"
	"github.com/skodak/sloppator/go/internal/store"
	"github.com/skodak/sloppator/go/internal/webui"
)

// version is set at build time: -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sloppator:", err)
		os.Exit(1)
	}
}

const usageText = `Usage:
  sloppator --web                  start the web UI
  sloppator --demo                 a stash of possums to try things on, not your own; about 5 minutes
  sloppator --demo-big             the same with 79 possums on a beach; half an hour or more
  sloppator --demo-remove          delete these demos, after a question
  sloppator --doctor               check the stash for damage
  sloppator --backup=FILE.tgz      pack the stash into a file
  sloppator --version

Settings, saved in the stash. Without a value they ask. Also together with --web:
  --password[=NEW]                 set or remove the web password
  --listen[=ADDR[:PORT]]           where to listen (default 127.0.0.1:8090)
  --hosts[=NAME,NAME]              DNS names to answer to, such as mymac.local
  --api[=ADDR[:PORT]]              where mlx-serve is (default 127.0.0.1:11234)
  --api-key[=KEY]                  its API key; asks only when none is saved

With any of them:
  --stash=DIR                      use another stash folder (default ~/.sloppator/)
`

func usage(fs *flag.FlagSet) {
	fmt.Fprint(fs.Output(), usageText)
	if dir, err := home(); err == nil {
		fmt.Fprintf(fs.Output(), "\nConfig file: %s\n", filepath.Join(dir, "config.json"))
	}
}

// takeArg pulls --name or --name=VALUE out of args. Such an option is not a
// flag.Flag because it is both a switch and an option, which package flag cannot say.
func takeArg(args []string, want string) (rest []string, found bool, value string) {
	for _, a := range args {
		name, val, _ := strings.Cut(a, "=")
		if name == "-"+want || name == "--"+want {
			found, value = true, val
			continue
		}
		rest = append(rest, a)
	}
	return rest, found, value
}

// stashDir is --stash, "" for the default folder.
var stashDir string

// stashArg takes --stash=DIR or --stash DIR out of args: like --web it goes with
// every command.
func stashArg(args []string) (rest []string, err error) {
	stashDir = ""
	for i := 0; i < len(args); i++ {
		name, val, hasVal := strings.Cut(args[i], "=")
		if name != "-stash" && name != "--stash" {
			rest = append(rest, args[i])
			continue
		}
		if !hasVal && i+1 < len(args) {
			i++
			val = args[i]
		}
		if val == "" || strings.HasPrefix(val, "-") {
			return nil, errors.New("--stash needs a folder: --stash=DIR")
		}
		if stashDir, err = config.ExpandHome(val); err != nil {
			return nil, err
		}
	}
	return rest, nil
}

// home is the folder with everything in it.
func home() (string, error) {
	if stashDir != "" {
		return stashDir, nil
	}
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	if d := sandboxDir(dir); d != "" {
		return d, nil
	}
	return dir, nil
}

// examples fills a new stash.
func examples(st *store.Store) error {
	if !st.New {
		return nil
	}
	return st.AddExample()
}

// settings are the options that are saved in the stash: nil = not given, "" = to be
// asked for.
type settings struct{ password, listen, hosts, endpoint, apiKey *string }

// runStash saves what is given and then, with web, starts the web UI, fill is
// "demo" or "demo-big" (demo.go).
func runStash(set settings, web bool, fill string) error {
	return withStore(func(cfg *config.Config, st *store.Store) error {
		if web && inSandbox() {
			if err := checkStart(st); err != nil {
				return err
			}
		}
		if fill == "" {
			if err := examples(st); err != nil {
				return err
			}
		}
		pwFile := filepath.Join(filepath.Dir(cfg.Path()), "password")
		cfg, err := saveSettings(cfg, st, set, pwFile)
		if err != nil || !web {
			return err
		}
		if webui.NeedsPassword(cfg.Web.Listen, pwFile) {
			who := "Other machines"
			if inSandbox() {
				who = "All programs on your Mac"
			}
			fmt.Fprintf(os.Stderr, "%s can connect to %s, so it needs a password.\n", who, cfg.Web.Listen)
			password, err := askNewPassword("New web password: ", false)
			if err != nil {
				return err
			}
			if err := savePassword(st, pwFile, password); err != nil {
				return err
			}
		}
		var run *setup.DemoRun
		if fill != "" {
			if cfg, run, err = demo(cfg, st, fill == "demo-big"); err != nil {
				return err
			}
		}
		s := webui.New(cfg, st, version, pwFile)
		if run != nil {
			run.Album = s.Album
			s.LastLine = fmt.Sprintf("The demo is being made: %d images are in the queue, and more comes from them. Keep Sloppator running!", run.Queued)
			s.Extra = run.Follow
		}
		s.Sandbox = inSandbox()
		return s.Serve(os.Stderr, cfg.Web.Listen)
	})
}

func saveSettings(cfg *config.Config, st *store.Store, set settings, pwFile string) (*config.Config, error) {
	for _, o := range []struct {
		value       *string
		read        func(string) (string, error)
		ask         string
		now         func(*config.Config) string
		save        func(*config.Config, string) error
		name, after string
	}{
		{set.listen, askLine, "Listen on ADDR[:PORT] (just Enter for " + config.DefaultListen + "): ",
			func(c *config.Config) string { return c.Web.Listen }, (*config.Config).SetListen, "--listen", "listens on"},
		{set.hosts, askLine, "DNS names to answer to, all of them (just Enter for the default): ",
			func(c *config.Config) string { return strings.Join(c.Web.Hosts, ", ") }, (*config.Config).SetHosts, "--hosts", "answers to"},
		// The key after its address, as another address forgets it.
		{set.endpoint, askLine, "Address of mlx-serve (just Enter for " + config.DefaultEndpoint + "): ",
			func(c *config.Config) string { return c.Endpoint }, (*config.Config).SetEndpoint, "--api", "uses mlx-serve at"},
		{set.apiKey, askHidden, "API key of mlx-serve (just Enter for none): ",
			func(c *config.Config) string {
				if c.APIKey == "" {
					return "no API key"
				}
				return "an API key"
			}, (*config.Config).SetAPIKey, "--api-key", "sends"},
	} {
		if o.value == nil {
			continue
		}
		v := *o.value
		// The first command comes back with arrow up: a key that is there is not asked for again.
		if v == "" && o.value == set.apiKey && cfg.APIKey != "" {
			fmt.Fprintln(os.Stderr, "the API key is saved already; to change it: Settings, LLM API endpoint")
			continue
		}
		if v == "" {
			var err error
			if v, err = o.read("Now: " + o.now(cfg) + "\n" + o.ask); err != nil {
				return nil, fmt.Errorf("%s: %w", o.name, err)
			}
		}
		n, err := cfg.Update(func(c *config.Config) error { return o.save(c, strings.TrimSpace(v)) })
		if err != nil {
			return nil, fmt.Errorf("%s: %w", o.name, err)
		}
		// Read again: Update keeps the old one where nothing changed.
		if cfg, _, err = config.Load(filepath.Dir(n.Path())); err != nil {
			return nil, err
		}
		fmt.Fprintf(os.Stderr, "saved: %s %s from the next start on\n", o.after, o.now(cfg))
	}
	if set.password != nil {
		return cfg, changePassword(st, pwFile, *set.password)
	}
	return cfg, nil
}

func run(args []string) error {
	args, err := stashArg(args)
	if err != nil {
		return err
	}
	args, web, value := takeArg(args, "web")
	if value != "" {
		return errors.New("--web takes no value; the password is set with --password")
	}
	args, remove, value := takeArg(args, "demo-remove")
	if remove {
		if value != "" || web || len(args) != 0 {
			return errors.New("--demo-remove goes alone")
		}
		return removeDemo()
	}
	fill := "" // which demo
	for _, name := range []string{"demo", "demo-big"} {
		var given bool
		if args, given, value = takeArg(args, name); value != "" {
			return fmt.Errorf("--%s takes no value", name)
		} else if given {
			fill, web = name, true
		}
	}
	var set settings
	saving := false
	for name, to := range map[string]**string{"password": &set.password, "listen": &set.listen, "hosts": &set.hosts,
		"api": &set.endpoint, "api-key": &set.apiKey} {
		var given bool
		var v string
		if args, given, v = takeArg(args, name); given {
			*to, saving = &v, true
		}
	}
	for _, a := range args {
		switch name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "="); {
		case !strings.HasPrefix(a, "-"):
		case name == "host":
			return errors.New("--host is now --listen=ADDR[:PORT], and is saved")
		}
	}
	if (web || saving) && (len(args) == 0 || !slices.Contains([]string{"-h", "-help", "--help"}, args[0])) {
		if len(args) != 0 {
			return fmt.Errorf("%q does not go with these options; values come after =, as in --listen=0.0.0.0:8090", args[0])
		}
		if fill != "" && stashDir == "" {
			if stashDir, err = demoStash(fill); err != nil {
				return err
			}
		}
		return runStash(set, web, fill)
	}
	fs := flag.NewFlagSet("sloppator", flag.ContinueOnError)
	checkUp := fs.Bool("doctor", false, "look for damage in the stash and exit")
	var backupFile string
	fs.Func("backup", "pack the stash into the new `FILE.tgz` and exit", func(v string) error {
		if v == "" {
			return errors.New("needs a file name")
		}
		backupFile = v
		return nil
	})
	showVersion := fs.Bool("version", false, "print version and exit")
	fs.Usage = func() { usage(fs) }

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		usage(fs)
		return fmt.Errorf("what is %q? Images are made in the web UI: sloppator --web", strings.Join(fs.Args(), " "))
	}
	if *showVersion {
		fmt.Println("sloppator", version)
		fmt.Println("MIT license, see: https://github.com/skodak/sloppator")
		return nil
	}
	if *checkUp {
		return doctor(os.Stdout)
	}
	if backupFile != "" {
		return backup(os.Stdout, backupFile)
	}
	usage(fs)
	return nil
}

// withStore loads the config and opens the database for fn.
func withStore(fn func(*config.Config, *store.Store) error) error {
	dir, err := home()
	if err != nil {
		return err
	}
	cfg, created, err := config.Load(dir)
	if err != nil {
		return err
	}
	if created {
		fmt.Fprintf(os.Stderr, "wrote default config %s\n", cfg.Path())
		if cfg, err = setUpSandbox(os.Stderr, cfg); err != nil {
			return err
		}
	}
	st, err := store.Open(dir)
	if err != nil {
		return err
	}
	defer st.Close()
	// Only now, as nothing is written to a stash that is refused.
	// Not worth failing: the same sizes are used either way.
	if n, err := cfg.KeepSizes(); err == nil {
		cfg = n
	}
	return fn(cfg, st)
}
