package webui

import "testing"

func TestDiffHTML(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		exact bool
		want  string
	}{
		{"a red cat", "a blue cat", false, "a <del>red</del><ins>blue</ins> cat"},
		{"one\ntwo", "one two", false, "one two"},
		{"one\ntwo", "one two", true, `one<del><span class="ws">↵</span>` + "\n" + `</del><ins><span class="ws">·</span></ins>two`},
		{"x<y", "x<y & z", false, "x&lt;y<ins> &amp; z</ins>"},
		{"same", "same", true, "same"},
	} {
		if got := string(diffHTML(c.a, c.b, c.exact)); got != c.want {
			t.Errorf("diff(%q, %q, %v)\n got %q\nwant %q", c.a, c.b, c.exact, got, c.want)
		}
	}
	if !sameWords("a  b\n", "a b") || sameWords("a b", "a c") {
		t.Error("sameWords")
	}
}
