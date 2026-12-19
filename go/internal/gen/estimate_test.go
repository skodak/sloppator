package gen

import (
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/store"
)

func TestEstimate(t *testing.T) {
	s := time.Second
	earlier := []store.Timing{{Size: "1024x1024", Duration: 20 * s}, {Size: "1024x1024", Duration: 90 * s}, // one loaded the model
		{Size: "1024x1024", Duration: 22 * s}, {Size: "512x512", Duration: 4 * s}}
	for size, want := range map[string]time.Duration{
		"1024x1024": 22 * s,
		"512x512":   4 * s,
		"1024x1536": 33 * s, // scaled from the nearest
		"2048x2048": 0,      // too far from anything
		"bad":       0,
	} {
		if got, ok := Estimate(earlier, size); got.Round(s) != want || ok != (want != 0) {
			t.Errorf("Estimate(%s) = %v %v, want %v", size, got, ok, want)
		}
	}
	if _, ok := Estimate(nil, "512x512"); ok {
		t.Error("a guess from nothing")
	}
}
