package gen

import "testing"

func TestVideoSizeLike(t *testing.T) {
	for size, want := range map[string]string{"1024x1024": "640x640", "1344x752": "1024x576", "768x1344": "576x1024",
		"1600x1200": "768x512", "800x1200": "512x768", "": "704x448", "8000x100": "1024x576"} {
		if got := VideoSizeLike(size); got != want {
			t.Errorf("%s: %s, want %s", size, got, want)
		}
	}
}

func TestCheckVideo(t *testing.T) {
	for _, s := range VideoSizes {
		w, h, _ := dims(s)
		if w%64 != 0 || h%64 != 0 || CheckVideo(s, 5) != nil {
			t.Errorf("size %s", s)
		}
	}
	if CheckVideo("1920x1088", 6) == nil || CheckVideo("704x448", 8) != nil || CheckVideo("704x448", 9) == nil {
		t.Error("lengths")
	}
}
