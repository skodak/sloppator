package webui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

func TestSlopPit(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	f, _ := st.CreateFolder(0, "f")
	p1, v1, _ := newPrompt(st, f.ID, "one")
	p2, v2, _ := newPrompt(st, f.ID, "two")
	add := func(p, v int64) *store.Image {
		t.Helper()
		img := &store.Image{PromptID: p, RevisionID: v, Prompt: "x", Request: []byte(`{}`), ConfigName: "default", Size: "16x16"}
		if err := st.AddImage(img, pngBytes(t)); err != nil {
			t.Fatal(err)
		}
		return img
	}
	a, b, d := add(p1.ID, v1.ID), add(p2.ID, v2.ID), add(p1.ID, v1.ID)
	addr := func(p int64, img *store.Image) string {
		return "/?folder=" + itoa(f.ID) + "&prompt=" + itoa(p) + "&image=" + itoa(img.ID)
	}
	next := func(q string) string { t.Helper(); return strings.TrimSpace(c.get("/new/next?" + q).Body.String()) }
	for _, x := range []struct{ q, want string }{
		{"after=0", addr(p1.ID, a)},
		{"after=" + itoa(a.ID), addr(p2.ID, b)}, // of another prompt
		{"after=" + itoa(b.ID), addr(p1.ID, d)},
		{"after=" + itoa(d.ID), addr(p1.ID, a)}, // from the start again
		{"id=" + itoa(b.ID), addr(p2.ID, b)},
		{"id=999", ""},
	} {
		// The parameters are in the order of url.Values.
		got, _ := url.Parse(next(x.q))
		want, _ := url.Parse(x.want)
		if got.Query().Encode() != want.Query().Encode() {
			t.Errorf("%s: %s, not %s", x.q, got, want)
		}
	}
	body := must(t, c.get("/col/sloppit"), 200, `title="3 fresh drips:`, "/img/"+a.UUID+".thumb")
	if strings.Index(body, a.UUID) > strings.Index(body, b.UUID) || strings.Index(body, b.UUID) > strings.Index(body, d.UUID) {
		t.Error("not oldest first")
	}
	// Going on after a deleted one.
	if _, err := st.DeleteImage(a.ID); err != nil {
		t.Fatal(err)
	}
	if u := next("after=" + itoa(a.ID)); !strings.Contains(u, "image="+itoa(b.ID)) {
		t.Errorf("after a deleted one: %s", u)
	}
	ids := itoa(b.ID) + "," + itoa(d.ID)
	must(t, c.act("/new/seen", nil), 200, "Marked 2 drips as seen.", ids)
	if r := c.get("/new/next?after=0"); r.Code != 204 {
		t.Errorf("nothing is new: %d", r.Code)
	}
	must(t, c.get("/col/sloppit"), 200, " hidden>")
	must(t, c.act("/new/restore", url.Values{"ids": {ids + ",999"}}), 200, "Fresh again.")
	if n, _ := st.UnseenTotal(); n != 2 {
		t.Errorf("%d new after Undo", n)
	}
}
