package webui

import (
	"fmt"
	"strings"
	"testing"
)

func TestDripSplash(t *testing.T) {
	seen := map[string]bool{}
	for i := range 1000 {
		name := fmt.Sprintf("0197f0a0-0000-7000-8000-%012x", i)
		p := dripSplash(name)
		if p != dripSplash(name) {
			t.Fatalf("%s: not the same twice", name)
		}
		if seen[p] || !strings.HasPrefix(p, "M0 0H") || strings.Contains(p, "NaN") {
			t.Fatalf("%s: %s", name, p)
		}
		seen[p] = true
	}
}
