package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/setup"
	"github.com/skodak/sloppator/go/internal/store"
)

// generate makes one image. With text, it goes to the prompt in o.folder
// whose current version is exactly that text (created if none); without,
// to prompt o.promptID's current version. The CLI calls mlx-serve directly
// (no queue) and simply fails on any problem.
func generate(cfg *config.Config, st *store.Store, o options, text string) error {
	var (
		p   store.Prompt
		v   store.Version
		err error
	)
	if len(cfg.Configs) == 0 {
		if cfg, err = setup.Auto(context.Background(), cfg); err != nil {
			return fmt.Errorf("no image model is set, and none could be chosen: %w", err)
		}
		fmt.Fprintf(os.Stderr, "chose the image model %s\n", cfg.DefaultName())
	}
	if o.folder != "" {
		f, err := st.FolderByPath(o.folder)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w (create it with: sloppator mkdir %s)", err, o.folder)
		}
		if err != nil {
			return err
		}
		var created bool
		if p, v, created, err = st.FindOrCreatePrompt(f.ID, text, "cli"); err != nil {
			return err
		}
		if created {
			fmt.Fprintf(os.Stderr, "new prompt #%d in %s\n", p.ID, o.folder)
		}
	} else {
		if p, err = st.Prompt(o.promptID); err != nil {
			return fmt.Errorf("prompt #%d: %w", o.promptID, err)
		}
		if p.Edits() {
			return fmt.Errorf("prompt #%d edits an image: use the web UI", p.ID)
		}
		if v, err = st.LatestVersion(p.ID); errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("prompt #%d has no saved text yet", p.ID)
		} else if err != nil {
			return err
		}
	}

	presetName := o.preset
	if presetName == "" {
		if presetName, err = st.InheritedConfig(p.ID); err != nil {
			return err
		}
		if presetName == "" {
			presetName = cfg.DefaultName()
		}
	}
	sp := gen.Spec{VersionID: v.ID, ConfigName: presetName, Size: o.size}
	if o.seed >= 0 {
		sp.Seed = &o.seed
	}
	job, err := gen.Prepare(cfg, st, sp)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(os.Stderr, "prompt #%d rev%d config=%s model=%s seed=%d size=%s\n",
		p.ID, v.Number, presetName, job.Req.Model, job.Req.Seed, job.Req.Size)
	client := &mlx.Client{Endpoint: cfg.Endpoint, APIKey: cfg.APIKey}
	img, err := job.Run(ctx, client, st, 0, false, func(pr mlx.Progress) {
		if pr.Total > 0 {
			fmt.Fprintf(os.Stderr, "\r%s %d/%d   ", pr.Stage, pr.Step, pr.Total)
		} else {
			fmt.Fprintf(os.Stderr, "\r%s...   ", pr.Stage)
		}
	})
	fmt.Fprint(os.Stderr, "\r\033[K")
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "image %s in %s\n", img.UUID, img.Duration.Round(100*time.Millisecond))
	fmt.Println(filepath.Join(st.Dir, filepath.FromSlash(img.File)))
	return nil
}
