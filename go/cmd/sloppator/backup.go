package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// backup writes the whole stash to a .tgz file. Like doctor, it makes no stash
// and upgrades none.
func backup(out io.Writer, file string) error {
	dir, err := home()
	if err != nil {
		return err
	}
	if file, err = config.ExpandHome(file); err != nil {
		return err
	}
	// Ctrl+C: no half of a backup stays.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	n, err := store.Backup(ctx, dir, file)
	if ctx.Err() != nil && err != nil {
		return errors.New("stopped, no backup was made")
	}
	if err != nil {
		return err
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: %d files of %s, %.1f MB\n", file, n, dir, float64(info.Size())/1e6)
	return nil
}
