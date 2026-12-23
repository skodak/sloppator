package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// doctor prints what is wrong with the stash; an error when something is. It
// makes no stash and upgrades none, so it does not use withStore.
func doctor(out io.Writer) error {
	dir, err := home()
	if err != nil {
		return err
	}
	for _, f := range []string{"config.json", "database.sqlite"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return fmt.Errorf("no stash to look at: %w", err)
		}
	}
	cfg, _, cfgErr := config.Load(dir)
	r, err := store.Examine(dir, func(name string) bool {
		if cfgErr != nil {
			return true // unknown; the config is reported itself
		}
		_, ok := cfg.Presets[name]
		return ok
	})
	if err != nil {
		return err
	}
	if cfgErr != nil {
		r.Problems = append([]string{cfgErr.Error()}, r.Problems...)
	}
	fmt.Fprintf(out, "%s: %d folders, %d prompts, %d revisions, %d images, %d waiting jobs\n",
		dir, r.Folders, r.Prompts, r.Revisions, r.Images, r.Waiting)
	for _, p := range r.Problems {
		fmt.Fprintln(out, "-", p)
	}
	switch len(r.Problems) {
	case 0:
		fmt.Fprintln(out, "No problems found.")
		return nil
	case 1:
		return errors.New("1 problem found, nothing was changed")
	}
	return fmt.Errorf("%d problems found, nothing was changed", len(r.Problems))
}
