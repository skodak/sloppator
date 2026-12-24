package webui

import (
	"fmt"
	"slices"
	"strings"
)

// sizeGroup is a part of the list of sizes in a dropdown, those of one shape.
type sizeGroup struct {
	Name  string
	Sizes []string
}

// Shape is the name for scripts and CSS.
func (g sizeGroup) Shape() string { return strings.ToLower(g.Name) }

// sizeGroups sorts sizes by shape for a dropdown, each from small to big; empty ones are left out.
func sizeGroups(list []string) []sizeGroup {
	all := []sizeGroup{{Name: "Square"}, {Name: "Landscape"}, {Name: "Portrait"}}
	area := func(size string) int {
		var w, h int
		fmt.Sscanf(size, "%dx%d", &w, &h)
		return w * h
	}
	for _, s := range list {
		var w, h int
		if n, _ := fmt.Sscanf(s, "%dx%d", &w, &h); n != 2 {
			continue
		}
		g := &all[0]
		if w > h {
			g = &all[1]
		} else if w < h {
			g = &all[2]
		}
		g.Sizes = append(g.Sizes, s)
	}
	for _, g := range all {
		slices.SortStableFunc(g.Sizes, func(a, b string) int { return area(a) - area(b) })
	}
	return slices.DeleteFunc(all, func(g sizeGroup) bool { return len(g.Sizes) == 0 })
}
