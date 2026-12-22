package gen

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/skodak/sloppator/go/internal/config"
)

// ShuffleLoRAs are up to n different variations of the LoRAs, never as they are:
// strengths up to spread away from their own, in the same order. With the same seed
// they change small details of an image.
func ShuffleLoRAs(loras []config.LoRA, n int, spread float64) [][]config.LoRA {
	key := func(ls []config.LoRA) string { return fmt.Sprintf("%v", ls) }
	seen := map[string]bool{key(loras): true}
	var out [][]config.LoRA
	for tries := 0; len(out) < n && tries < 200*n; tries++ {
		ls := slices.Clone(loras)
		for i := range ls {
			if spread > 0 {
				ls[i].Scale = math.Round((ls[i].Scale+(rand.Float64()*2-1)*spread)*1000) / 1000
			}
		}
		if k := key(ls); !seen[k] {
			seen[k] = true
			out = append(out, ls)
		}
	}
	return out
}
