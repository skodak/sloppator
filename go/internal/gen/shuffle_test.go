package gen

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
)

func TestShuffleLoRAs(t *testing.T) {
	a, b, c := config.LoRA{Path: "/a", Scale: 1}, config.LoRA{Path: "/b", Scale: 0.8}, config.LoRA{Path: "/c", Scale: 0.5}
	src := []config.LoRA{a, b, c}
	got := ShuffleLoRAs(src, 20, 0.05)
	seen := map[string]bool{}
	for _, ls := range got {
		for i, l := range ls {
			if l.Path != src[i].Path || math.Abs(l.Scale-src[i].Scale) > 0.0501 {
				t.Errorf("%v from %v", ls, src)
			}
		}
		seen[fmt.Sprint(ls)] = true
	}
	if len(seen) != 20 || !slices.Equal(src, []config.LoRA{a, b, c}) {
		t.Errorf("%d different, source now %v", len(seen), src)
	}
}
