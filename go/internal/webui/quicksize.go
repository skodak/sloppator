package webui

import (
	"fmt"
	"strings"
)

// quickSize is a shape of images in two sizes, for "Generate now" of a chat.
type quickSize struct {
	Shape      string // square, landscape or portrait
	Small, Big string // WxH
}

// quickSizes makes them of the list of sizes: big is the largest of the shape there, small
// the smallest if it has at most half its pixels, else half of big each way. A shape
// that is not in the list is another one turned, or a square of 1024.
func quickSizes(list []string) []quickSize {
	type wh struct{ w, h int }
	area := func(s wh) int { return s.w * s.h }
	var small, big [3]wh // square, landscape, portrait
	for _, s := range list {
		var x wh
		if n, _ := fmt.Sscanf(s, "%dx%d", &x.w, &x.h); n != 2 {
			continue
		}
		i := 0
		if x.w > x.h {
			i = 1
		} else if x.w < x.h {
			i = 2
		}
		if area(x) > area(big[i]) {
			big[i] = x
		}
		if small[i].w == 0 || area(x) < area(small[i]) {
			small[i] = x
		}
	}
	for i := 1; i <= 2; i++ {
		if o := 3 - i; big[i].w == 0 && big[o].w != 0 {
			big[i], small[i] = wh{big[o].h, big[o].w}, wh{small[o].h, small[o].w}
		}
	}
	for i, x := range []wh{{1024, 1024}, {1024, 768}, {768, 1024}} {
		if big[i].w == 0 {
			big[i], small[i] = x, x
		}
	}
	half := func(n int) int { return max(256, (n/2+16)/32*32) } // the step of Qwen-Image
	var out []quickSize
	for i, name := range strings.Fields("square landscape portrait") {
		if area(small[i])*2 > area(big[i]) {
			small[i] = wh{half(big[i].w), half(big[i].h)}
		}
		out = append(out, quickSize{name, fmt.Sprintf("%dx%d", small[i].w, small[i].h), fmt.Sprintf("%dx%d", big[i].w, big[i].h)})
	}
	return out
}
