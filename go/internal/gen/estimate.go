package gen

import (
	"math"
	"slices"
	"time"

	"github.com/skodak/sloppator/go/internal/store"
)

// Estimate guesses how long an image of this size takes from earlier ones
// (newest first) made with the same settings: the median of the latest ten
// nearest in size, by the number of pixels. Sizes too far apart say nothing
// about each other (the time grows faster than the pixels): then false.
func Estimate(earlier []store.Timing, size string) (time.Duration, bool) {
	w, h, ok := dims(size)
	if !ok {
		return 0, false
	}
	far := func(t store.Timing) (ratio, dist float64) {
		tw, th, ok := dims(t.Size)
		if !ok {
			return 0, math.Inf(1)
		}
		ratio = float64(w*h) / float64(tw*th)
		return ratio, math.Abs(math.Log(ratio))
	}
	best := math.Inf(1)
	for _, t := range earlier {
		_, d := far(t)
		best = min(best, d)
	}
	if best > math.Log(2.3) {
		return 0, false
	}
	var ds []time.Duration
	for _, t := range earlier {
		if ratio, d := far(t); d <= best+0.05 && len(ds) < 10 {
			ds = append(ds, time.Duration(float64(t.Duration)*ratio))
		}
	}
	slices.Sort(ds)
	return ds[len(ds)/2], true
}
