// Command sloppator generates images through mlx-serve and records them.
//
//	sloppator --folder=PATH [--config=NAME] [--seed=N] [--size=WxH] "prompt"
//	sloppator --prompt=ID   [--config=NAME] [--seed=N] [--size=WxH]
//	sloppator ls [PATH]
//	sloppator mkdir PATH
//	sloppator --doctor
//	sloppator --backup=FILE.tgz
//	sloppator --web[=NEWPASSWORD] [--host=ADDR[:PORT]] [--endpoint=URL]
//
// Each takes --stash=DIR, the folder of the config, database and images.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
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
  sloppator --folder=PATH [options] "prompt"   generate into the prompt in PATH with this
                                              exact text (created if there is none)
  sloppator --prompt=ID [options]              generate from a prompt's current revision
  sloppator ls [PATH]                          list folders and prompts
  sloppator mkdir PATH                         create folders (like mkdir -p)
  sloppator --web[=NEWPASSWORD]                run the web UI; with a new password,
                                              set it first and log everyone out
    --host=ADDR[:PORT]                        listen there (default: web.listen in
                                              the config, else 127.0.0.1:8090);
                                              0.0.0.0 is every network and needs
                                              a password
    --endpoint=URL                            where mlx-serve is (default: endpoint
                                              in the config, a new one has
                                              http://127.0.0.1:11234)
  sloppator --doctor                           look for damage in the stash: missing
                                              files, broken links; changes nothing
  sloppator --backup=FILE.tgz                  pack the whole stash into a new file;
                                              the web UI may run meanwhile
  sloppator --version

PATH is folder names joined by "/", e.g. Rooftop/ch1/p3.

Every command takes --stash=DIR: your stash, the folder with everything in it
(config.json, password, AI instructions, database, images). A new one is made
when it does not exist. Default: ~/.sloppator.

Options:
`

func usage(fs *flag.FlagSet) {
	fmt.Fprint(fs.Output(), usageText)
	fs.PrintDefaults()
	if dir, err := home(); err == nil {
		fmt.Fprintf(fs.Output(), "\nConfig file: %s\n", filepath.Join(dir, "config.json"))
	}
}

type options struct {
	folder, preset, size string
	promptID, seed       int64
}

// webArg pulls --web / --web=PASSWORD out of args. It is not a flag.Flag
// because it is both a switch and an option, which package flag cannot say.
func webArg(args []string) (rest []string, web bool, password string) {
	for _, a := range args {
		name, val, hasVal := strings.Cut(a, "=")
		if name == "-web" || name == "--web" {
			web = true
			if hasVal {
				password = val
			}
			continue
		}
		rest = append(rest, a)
	}
	return rest, web, password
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
	return config.Dir()
}

func runWeb(args []string, password string) error {
	fs := flag.NewFlagSet("sloppator --web", flag.ContinueOnError)
	var host, endpoint *string
	fs.Func("host", "listen on `ADDR[:PORT]`", func(v string) error { host = &v; return nil })
	fs.Func("endpoint", "`URL` of mlx-serve", func(v string) error { endpoint = &v; return nil })
	fs.Usage = func() { fmt.Fprint(fs.Output(), strings.TrimSuffix(usageText, "\nOptions:\n")) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("--web takes only --host and --endpoint, got %s", strings.Join(fs.Args(), " "))
	}
	return withStore(func(cfg *config.Config, st *store.Store) error {
		if st.New {
			if err := st.AddExamples(); err != nil {
				return err
			}
		}
		if host != nil {
			if err := cfg.SetListen(*host); err != nil {
				return fmt.Errorf("--host: %w", err)
			}
		}
		if endpoint != nil {
			if err := cfg.SetEndpoint(*endpoint); err != nil {
				return fmt.Errorf("--endpoint: %w", err)
			}
		}
		pwFile := filepath.Join(filepath.Dir(cfg.Path()), "password")
		// The same one again, as from the shell history, logs nobody out.
		if password != "" && !webui.IsPassword(pwFile, password) {
			if err := webui.SetPassword(pwFile, password); err != nil {
				return err
			}
			if err := st.DeleteSessions(true); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "new web password saved in %s; all browsers logged out\n", pwFile)
		}
		return webui.New(cfg, st, version, pwFile).Serve(os.Stderr, cfg.Web.Listen)
	})
}

func run(args []string) error {
	args, err := stashArg(args)
	if err != nil {
		return err
	}
	args, web, password := webArg(args)
	if web {
		return runWeb(args, password)
	}
	fs := flag.NewFlagSet("sloppator", flag.ContinueOnError)
	var o options
	fs.StringVar(&o.folder, "folder", "", "folder `PATH` to generate into")
	fs.Int64Var(&o.promptID, "prompt", 0, "prompt `ID` to generate from")
	fs.StringVar(&o.preset, "config", "", "named configuration from config.json (default: inherited, else \"default\")")
	fs.Int64Var(&o.seed, "seed", -1, "seed (default: random)")
	fs.StringVar(&o.size, "size", "", "image size `WxH` (default: the first in Settings)")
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

	// Allow flags before and after positional arguments.
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
	if *showVersion {
		fmt.Println("sloppator", version)
		return nil
	}
	if *checkUp {
		if len(positional) != 0 {
			return errors.New("--doctor takes only --stash")
		}
		return doctor(os.Stdout)
	}
	if backupFile != "" {
		if len(positional) != 0 {
			return fmt.Errorf("--backup takes only --stash=DIR, got %s", strings.Join(positional, " "))
		}
		return backup(os.Stdout, backupFile)
	}

	if len(positional) > 0 {
		switch positional[0] {
		case "ls":
			if len(positional) > 2 {
				return errors.New("usage: sloppator ls [PATH]")
			}
			path := ""
			if len(positional) == 2 {
				path = positional[1]
			}
			return withStore(func(_ *config.Config, st *store.Store) error { return list(st, path) })
		case "mkdir":
			if len(positional) != 2 {
				return errors.New("usage: sloppator mkdir PATH")
			}
			return withStore(func(_ *config.Config, st *store.Store) error {
				f, err := st.MakeFolderPath(positional[1])
				if err != nil {
					return err
				}
				path, err := st.FolderPath(f.ID)
				if err != nil {
					return err
				}
				fmt.Println(path)
				return nil
			})
		}
	}

	switch {
	case o.folder != "" && o.promptID != 0:
		return errors.New("use either --folder or --prompt, not both")
	case o.folder != "":
		if len(positional) != 1 || positional[0] == "" {
			usage(fs)
			return errors.New("--folder needs exactly one quoted prompt")
		}
		return withStore(func(cfg *config.Config, st *store.Store) error {
			return generate(cfg, st, o, positional[0])
		})
	case o.promptID != 0:
		if len(positional) != 0 {
			return errors.New("--prompt takes no prompt text: it uses the prompt's current revision")
		}
		return withStore(func(cfg *config.Config, st *store.Store) error {
			return generate(cfg, st, o, "")
		})
	default:
		usage(fs)
		return errors.New("say where the image belongs: --folder=PATH \"prompt\" or --prompt=ID")
	}
}

// withStore loads the config and opens the database for fn.
func withStore(fn func(*config.Config, *store.Store) error) error {
	if stashDir == "" {
		if err := moveOldHome(); err != nil {
			return err
		}
	}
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
	}
	// Not worth failing: the same sizes are used either way.
	if n, err := cfg.KeepSizes(); err == nil {
		cfg = n
	}
	st, err := store.Open(dir)
	if err != nil {
		return err
	}
	defer st.Close()
	return fn(cfg, st)
}
