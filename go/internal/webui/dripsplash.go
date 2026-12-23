package webui

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"strings"
)

// dripSplash is the slop on a new image, an SVG path in a box of 32 by 32, drawn from the name
// of the image: each has its own, the same wherever and whenever it shows. Slop in the top
// left corner, two to four drips from its lower edge, and drops beside and below them.
func dripSplash(uuid string) string {
	h := fnv.New64a()
	h.Write([]byte(uuid))
	r := rand.New(rand.NewPCG(h.Sum64(), 0))
	in := func(a, b float64) float64 { return a + (b-a)*r.Float64() }

	var p, drops strings.Builder
	add := func(format string, a ...any) { fmt.Fprintf(&p, format, a...) }
	// Drawn the same way round as the slop, or there are holes where they overlap.
	drop := func(x, y, r float64) {
		fmt.Fprintf(&drops, "M%.1f %.1fa%.1f %.1f 0 1 1-.01 0Z", x, y-r, r, r)
	}
	width, deep := in(22, 28), in(12, 18)
	// The lower edge climbs from the left to the right corner.
	edge := func(x float64) float64 { return 3.5 + (deep-3.5)*(1-x/width) }

	n := 2 + r.IntN(3)
	slot := (width - 3) / float64(n)
	add("M0 0H%.1fQ%.1f %.1f %.1f %.1f", width, width+in(2, 4), in(2, 3.5), width-2, in(4, 5.5))
	longest := r.IntN(n)
	for i := n - 1; i >= 0; i-- { // from the right
		w := min(in(2.6, 5), slot*.68)
		left := float64(i)*slot + in(.3, slot-w-.8)
		right, top := left+w, edge(float64(i)*slot+slot/2)
		bottom := top + in(3, 8)
		if i == longest {
			bottom = in(24, 29)
		}
		bottom = min(bottom, 30)
		add("Q%.1f %.1f %.1f %.1fV%.1fA%.1f %.1f 0 0 1 %.1f %.1f", right, top, right, top+2, bottom-w/2, w/2, w/2, left, bottom-w/2)
		next := edge(float64(i) * slot)
		add("V%.1fQ%.1f %.1f %.1f %.1f", next+2, left, next, max(left-.8, 0), next-in(0, .8))
		if bottom < 26 && r.IntN(3) == 0 { // it let one go
			drop(left+w/2, bottom+in(2.2, 3), in(.9, 1.4))
		}
	}
	add("L0 %.1fZ", deep)
	for range 1 + r.IntN(3) {
		x := in(width*.6, 30)
		drop(x, edge(min(x, width))+in(6, 13), in(.8, 2))
	}
	return p.String() + drops.String()
}
