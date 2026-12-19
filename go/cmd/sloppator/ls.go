package main

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/skodak/sloppator/go/internal/store"
)

// list prints the folders and prompts directly under path ("" = top level).
func list(st *store.Store, path string) error {
	var id int64
	if path != "" {
		f, err := st.FolderByPath(path)
		if err != nil {
			return err
		}
		id = f.ID
	}
	folders, err := st.ChildFolders(id)
	if err != nil {
		return err
	}
	for _, f := range folders {
		cfg := ""
		if f.ConfigName.Valid {
			cfg = "  config=" + f.ConfigName.String
		}
		fmt.Printf("%s/%s\n", f.Name, cfg)
	}
	if id == 0 {
		return nil
	}
	prompts, err := st.Prompts(id)
	if err != nil {
		return err
	}
	for _, p := range prompts {
		title := p.Title
		if title == "" {
			title = firstLine(p.Latest.Text, 60)
		}
		flag := ""
		if p.NeedsWork {
			flag = "  needs-work"
		}
		fmt.Printf("#%-5d rev%-3d %3d img  %s%s\n", p.ID, p.Latest.Number, p.Images, title, flag)
	}
	return nil
}

// firstLine returns the first non-empty line of s, cut to n characters.
func firstLine(s string, n int) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if utf8.RuneCountInString(l) > n {
				r := []rune(l)
				return string(r[:n-1]) + "…"
			}
			return l
		}
	}
	return "(empty)"
}
