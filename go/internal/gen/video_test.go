package gen

import (
	"slices"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
)

func TestVideoSizeLike(t *testing.T) {
	for size, want := range map[string]string{"1024x1024": "640x640", "1344x752": "1024x576", "768x1344": "576x1024",
		"1600x1200": "768x512", "800x1200": "512x768", "": "768x512", "8000x100": "1024x576"} {
		if got := VideoSizeLike(size, config.DefaultSizes); got != want {
			t.Errorf("%s: %s, want %s", size, got, want)
		}
	}
	if got := VideoSizeLike("512x512", []string{"1920x1088"}); got != "1920x1088" {
		t.Errorf("only a big one: %s", got)
	}
	// An image in a built-in size becomes a video with nothing cut off.
	for _, size := range config.DefaultSizes {
		if v := VideoSizeLike(size, config.DefaultSizes); !SameShape(size, v) {
			t.Errorf("%s becomes %s", size, v)
		}
	}
}

func TestVideoSizes(t *testing.T) {
	if got := VideoSizes(config.DefaultSizes); !slices.Equal(got, config.DefaultSizes) {
		t.Errorf("a built-in size is not good for videos: %v", got)
	}
	if got := VideoSizes([]string{"800x608", "704x448", "4096x4096"}); !slices.Equal(got, []string{"704x448"}) {
		t.Errorf("%v", got)
	}
	if got := VideoSizes([]string{"800x608"}); !slices.Equal(got, config.DefaultSizes) {
		t.Errorf("none: %v", got)
	}
}

func TestCheckVideo(t *testing.T) {
	if CheckVideo("1920x1088", 5) != nil || CheckVideo("1920x1088", 6) == nil || CheckVideo("704x448", 8) != nil || CheckVideo("704x448", 9) == nil {
		t.Error("lengths")
	}
	for _, s := range []string{"700x448", "704x440", "0x0", "", "x"} {
		if CheckVideo(s, 2) == nil {
			t.Errorf("size %q", s)
		}
	}
}
