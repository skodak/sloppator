package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/safefile"
	"github.com/skodak/sloppator/go/internal/setup"
	"github.com/skodak/sloppator/go/internal/store"
)

// demoStash is the stash of --demo or --demo-big when --stash names none: one of its own beside the usual one, so that
// it can be deleted as a whole. A new one gets the settings of the usual one, with the password, as it is
// the same mlx-serve and the same user.
func demoStash(name string) (string, error) {
	usual, err := home()
	if err != nil {
		return "", err
	}
	dir, err := demoDir(name)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err == nil || !errors.Is(err, os.ErrNotExist) {
		return dir, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for _, file := range []string{"password", "config.json"} { // the config last: with it the stash is there
		b, err := os.ReadFile(filepath.Join(usual, file))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = safefile.Write(filepath.Join(dir, file), b)
		}
		if err != nil {
			return "", err
		}
	}
	return dir, nil
}

// demoDir is the folder of a demo.
func demoDir(name string) (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	if workspace := filepath.Join(systemRoot, "workspace"); inSandbox() {
		if fi, err := os.Stat(workspace); err == nil && fi.IsDir() {
			return filepath.Join(workspace, "sloppator-"+name), nil
		}
	}
	return dir + "-" + name, nil
}

// removeDemo deletes the demos, after a question. Nothing else in Sloppator deletes a stash, and this one only those that --demo
// and --demo-big make, never one named with --stash.
func removeDemo() error {
	if stashDir != "" {
		return errors.New("--demo-remove deletes only the demo, not another stash: leave out --stash")
	}
	var dirs []string
	for _, name := range []string{"demo", "demo-big"} {
		dir, err := demoDir(name)
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(dir, "config.json")); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if store.InUse(dir) {
			return errors.New("the demo is still running: stop it first, at the bottom left of its page")
		}
		dirs = append(dirs, dir)
	}
	if len(dirs) == 0 {
		fmt.Fprintln(os.Stderr, "There is no demo to delete.")
		return nil
	}
	answer, err := askLine("Did you have fun with the demo? Time to delete the demo data? (yes/no) ")
	if err != nil {
		return err
	}
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "yes" && a != "y" {
		fmt.Fprintln(os.Stderr, "Nothing was deleted.")
		return nil
	}
	for _, dir := range dirs {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	fmt.Fprintln(os.Stderr, "The possums are gone.")
	return nil
}

// demo fills a new stash with prompts and a long queue of images. The rest of it is for the web UI, as it
// needs these images (nil = nothing). One that has prompts stays as it is, and is only opened.
func demo(cfg *config.Config, st *store.Store, big bool) (*config.Config, *setup.DemoRun, error) {
	if n, err := st.PromptCount(); err != nil {
		return cfg, nil, err
	} else if n > 0 {
		fmt.Fprintln(os.Stderr, "the demo is there already:", st.Dir)
		return cfg, nil, nil
	}
	cfg, info, err := demoServer(cfg)
	if err == nil {
		info, err = demoModels(cfg, info)
	}
	if err != nil {
		return cfg, nil, err
	}
	if cfg, err = setup.DemoFill(cfg, info); err != nil {
		return cfg, nil, err
	}
	if p, err := cfg.Preset(config.Image, cfg.DefaultName(config.Image)); err != nil {
		return cfg, nil, err
	} else if !info.Has(p.Model) {
		return cfg, nil, fmt.Errorf("--demo needs %s, but mlx-serve does not have it", p.Model)
	}
	d, err := setup.Demo(cfg, st, big)
	return cfg, d, err
}

// demoServer checks how mlx-serve is set up: that it answers, and takes the API key. What is wrong it tells,
// one thing after another, and tries again when the user has put it right.
func demoServer(cfg *config.Config) (*config.Config, mlx.Info, error) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), setup.Timeout)
		info, err := (&mlx.Client{Endpoint: cfg.Endpoint, APIKey: cfg.APIKey}).Info(ctx)
		cancel()
		if err == nil {
			fmt.Fprintf(os.Stderr, "mlx-serve answers at %s\n", cfg.Endpoint)
			return cfg, info, nil
		}
		if strings.HasPrefix(err.Error(), "401") || strings.HasPrefix(err.Error(), "403") {
			what := "wants an API key"
			if cfg.APIKey != "" {
				what = "does not take this API key"
			}
			fmt.Fprintf(os.Stderr, "\nmlx-serve answers at %s, but %s: see its Settings, Server.\n", cfg.Endpoint, what)
			key, asked := askHidden("API key of mlx-serve: ")
			if asked != nil {
				return cfg, info, fmt.Errorf("mlx-serve %s: %w", what, err)
			}
			if cfg, err = cfg.Update(func(c *config.Config) error { return c.SetAPIKey(strings.TrimSpace(key)) }); err != nil {
				return cfg, info, err
			}
			continue
		}
		checks := []string{"mlx-serve is running, and its server is started"}
		if u, bad := url.Parse(cfg.Endpoint); bad != nil || !slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, u.Hostname()) {
			// Each of these stopped a real first start.
			checks = append(checks, "its Settings, Server: Host is 0.0.0.0",
				"macOS System Settings, Network, Firewall: mlx-serve may take incoming connections",
				"macOS System Settings, Privacy & Security, Local Network: mlx-serve is switched on")
		}
		checks = append(checks, "the address is right, else start with --api=ADDR[:PORT]")
		fmt.Fprintf(os.Stderr, "\nNothing answers at %s. Check that:\n", cfg.Endpoint)
		for i, c := range checks {
			fmt.Fprintf(os.Stderr, "  %d. %s\n", i+1, c)
		}
		if len(checks) > 2 {
			fmt.Fprintln(os.Stderr, "Said no when macOS asked? It never asks again: 3 and 4 are where to change your mind.")
		}
		if _, asked := askLine("Press Enter to try again (Ctrl+C to stop): "); asked != nil {
			return cfg, info, fmt.Errorf("--demo needs mlx-serve at %s: %w", cfg.Endpoint, err)
		}
	}
}

// demoModels asks the user to download the small models of the kinds mlx-serve does not have. Without
// the optional ones the demo has less in it.
func demoModels(cfg *config.Config, info mlx.Info) (mlx.Info, error) {
	for asked := false; ; asked = true {
		missing := setup.DemoMissing(info)
		needed := len(missing) > 0 && missing[0].Needed
		if len(missing) == 0 || asked && !needed {
			return info, nil
		}
		fmt.Fprintln(os.Stderr, "\nFor the whole demo, download in mlx-serve:")
		for _, m := range missing {
			optional := ", optional"
			if m.Needed {
				optional = ""
			}
			fmt.Fprintf(os.Stderr, "  %s   (%s, for %s%s)\n", m.ID, m.Size, m.For, optional)
		}
		ask := "Press Enter when they are there, or to go on without them: "
		if needed {
			ask = "Press Enter when they are there (Ctrl+C to stop): "
		}
		if _, err := askLine(ask); err != nil {
			if needed {
				return info, fmt.Errorf("%w: --demo needs %s", setup.ErrNoModels, missing[0].ID)
			}
			return info, nil // nobody to ask
		}
		client := &mlx.Client{Endpoint: cfg.Endpoint, APIKey: cfg.APIKey}
		ctx, cancel := context.WithTimeout(context.Background(), setup.Timeout)
		_, _ = client.Rescan(ctx) // older ones cannot, and need a restart
		again, err := client.Info(ctx)
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, "mlx-serve does not answer:", err)
			continue
		}
		info = again
	}
}
