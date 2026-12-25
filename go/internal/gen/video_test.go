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
	if CheckVideo("1920x1088", 5) != nil || CheckVideo("1920x1088", 6) == nil || CheckVideo("768x512", 20) != nil || CheckVideo("768x512", 21) == nil || CheckVideo("1024x576", 18) != nil || CheckVideo("1024x576", 19) == nil {
		t.Error("lengths")
	}
	for _, s := range []string{"700x448", "704x440", "0x0", "", "x"} {
		if CheckVideo(s, 2) == nil {
			t.Errorf("size %q", s)
		}
	}
}

func TestVideoFrames(t *testing.T) {
	const ltx, mini = "ddalcu/LTX-2.5-MLX-Serve-4bit", "ddalcu/MiniMax-H3-FL2VA-MLX-Serve-8bit"
	for seconds, want := range map[int][2]int{2: {49, 56}, 3: {73, 73}, 4: {97, 90}, 5: {121, 124}, 6: {145, 141}, 7: {169, 175}, 8: {193, 192}} {
		if a, b := videoFrames(config.Preset{Media: config.Video, Model: ltx}, 768, 512, seconds), videoFrames(config.Preset{Media: config.Video, Model: mini}, 768, 512, seconds); a != want[0] || b != want[1] {
			t.Errorf("%d seconds: %d and %d, want %v", seconds, a, b, want)
		}
	}
	if n := videoFrames(config.Preset{Media: config.Video, Model: "x/FastH3-Omni"}, 1536, 1024, 7); n != 158 { // 175 are too much to send
		t.Errorf("a big one: %d", n)
	}
	for _, size := range config.DefaultSizes {
		w, h, _ := dims(size)
		for s := 2; s <= MaxSeconds && CheckVideo(size, s) == nil; s++ {
			if n := videoFrames(config.Preset{Media: config.Video, Model: mini}, w, h, s); n%17 != 5 || n*w*h*3 > maxVideoRGB {
				t.Errorf("%s, %d seconds: %d frames", size, s, n)
			}
		}
	}
}
