package webui

import (
	"fmt"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
)

func TestQuickSizes(t *testing.T) {
	for _, c := range []struct {
		list []string
		want string
	}{
		{config.DefaultSizes, "[{square 512x512 1024x1024} {landscape 800x608 1600x1200} {portrait 608x800 1200x1600}]"},
		{[]string{"768x1344", "512x896"}, "[{square 512x512 1024x1024} {landscape 896x512 1344x768} {portrait 512x896 768x1344}]"},
		{[]string{"768x768"}, "[{square 384x384 768x768} {landscape 512x384 1024x768} {portrait 384x512 768x1024}]"},
	} {
		got := quickSizes(c.list)
		if s := fmt.Sprint(got); s != c.want {
			t.Errorf("%v:\n got %s\nwant %s", c.list, s, c.want)
		}
		for _, q := range got {
			if !config.ValidSize(q.Small) || !config.ValidSize(q.Big) {
				t.Errorf("not valid: %+v", q)
			}
		}
	}
}
