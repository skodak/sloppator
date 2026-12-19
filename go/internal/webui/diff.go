package webui

import (
	"html/template"
	"strings"
	"unicode"

	"github.com/sergi/go-diff/diffmatchpatch"
)

// diffHTML renders the change from a to b per character, grouped into
// readable chunks (DiffCleanupSemantic). With exact false, inserts and
// deletes that are only whitespace render as unchanged (an IDE's "ignore
// whitespace"); with exact true, changed line breaks show as ↵ and changed
// spaces as ·, so nothing is invisible.
func diffHTML(a, b string, exact bool) template.HTML {
	dmp := diffmatchpatch.New()
	dmp.DiffTimeout = 0
	diffs := dmp.DiffMain(a, b, false)
	diffs = dmp.DiffCleanupSemantic(diffs)
	var sb strings.Builder
	for _, d := range diffs {
		text := d.Text
		switch d.Type {
		case diffmatchpatch.DiffEqual:
			sb.WriteString(template.HTMLEscapeString(text))
		case diffmatchpatch.DiffInsert:
			if !exact && blank(text) {
				sb.WriteString(template.HTMLEscapeString(text))
				continue
			}
			sb.WriteString("<ins>" + marked(text, exact) + "</ins>")
		case diffmatchpatch.DiffDelete:
			if !exact && blank(text) {
				continue
			}
			sb.WriteString("<del>" + marked(text, exact) + "</del>")
		}
	}
	return template.HTML(sb.String())
}

func blank(s string) bool { return strings.TrimFunc(s, unicode.IsSpace) == "" }

// marked escapes s; in exact mode whitespace gets a visible mark.
func marked(s string, exact bool) string {
	s = template.HTMLEscapeString(s)
	if !exact {
		return s
	}
	r := strings.NewReplacer("\n", `<span class="ws">↵</span>`+"\n", " ", `<span class="ws">·</span>`, "\t", `<span class="ws">→</span>`)
	return r.Replace(s)
}

// sameWords reports whether a and b differ only in whitespace.
func sameWords(a, b string) bool {
	return strings.Join(strings.Fields(a), " ") == strings.Join(strings.Fields(b), " ")
}
