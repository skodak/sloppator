package webui

import (
	"net/url"
	"strings"
	"testing"
)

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

// Back and forth between two texts: the page of a revision tells which others have the same one, here and in other prompts.
func TestSameTexts(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "F")
	p, _, _ := newPrompt(st, f.ID, "a possum")
	for _, text := range []string{"a wet possum", "a possum", "a wet possum", "a possum\n"} {
		must(t, c.act("/parts/"+partOf(itoa(p.ID))+"/save", url.Values{"text": {text}}), 200)
	}
	other, _, _ := newPrompt(st, f.ID, "a wet possum")
	revs, _ := st.Revisions(p.Part) // newest first
	page := func(n int) string {
		return must(t, c.get("/col/diff?folder="+itoa(f.ID)+"&prompt="+itoa(p.ID)+"&diff="+itoa(revs[len(revs)-n].ID)), 200)
	}
	body := page(4)
	for _, want := range []string{">= rev2, this text<", ">rev3, same as rev1<", ">rev1<", ">rev5 (current)<", "Same text also in", "rev2 here", "rev1 of #" + itoa(other.ID)} {
		if !strings.Contains(body, want) {
			t.Errorf("rev4 lacks %q:\n%s", want, body)
		}
	}
	if body = page(5); strings.Contains(body, "Same text also in") || strings.Contains(body, "this text") { // a line break is a difference
		t.Error(body)
	}
}
