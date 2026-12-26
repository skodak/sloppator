package ai

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
)

type systemClient struct{ system string }

func (c *systemClient) Chat(_ context.Context, req mlx.ChatRequest, _ func(string)) (string, error) {
	c.system, _ = req.Messages[0].Content.(string)
	return "polka", nil
}

// A music model with a form of its own for the style has its own instructions; the user's file for all goes before them.
func TestSongInstructions(t *testing.T) {
	dir := t.TempDir()
	check := func(family, want string) {
		t.Helper()
		var c systemClient
		if _, err := Run(context.Background(), &c, mlx.ChatRequest{Model: "m"}, dir, Spec{Task: Write, Song: true, Family: family, Request: "a possum"}, nil, nil); err != nil || !strings.Contains(c.system, want) {
			t.Errorf("%s: no %q in %s %v", family, want, c.system, err)
		}
	}
	own := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check("", "slow country ballad")
	check(config.AceStep, "slow country ballad")
	check(config.HeartMuLa, "country,deep,male,sad")
	check(config.YuE, "deep male lead vocal")
	own("song.md", "all mine")
	check(config.AceStep, "all mine")
	check(config.HeartMuLa, "all mine")
	own("song-heartmula.md", "tags of mine")
	check(config.HeartMuLa, "tags of mine")
	check(config.YuE, "all mine")
}
