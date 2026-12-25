package store

import (
	"errors"
	"os"
	"slices"
	"testing"
)

func drawn(t *testing.T, st *Store, promptID, revID int64, origin string) Image {
	t.Helper()
	img := Image{PromptID: promptID, RevisionID: revID, Origin: origin, Size: "64x32", Request: []byte("{}")}
	if err := st.AddImage(&img, grayPNG(t, 64, 32, 9)); err != nil {
		t.Fatal(err)
	}
	return img
}

func srcNames(l []Source) (out []string) {
	for _, x := range l {
		out = append(out, x.Name)
	}
	return out
}

func there(st *Store, file string) bool {
	_, err := os.Stat(st.path(file))
	return err == nil
}

func TestEditPrompt(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	a, av, _ := newPrompt(st, f.ID, "A cook.")
	newPrompt(st, f.ID, "last")
	src := drawn(t, st, a.ID, av.ID, "generate")

	p, err := st.CreateEmptyPrompt(f.ID)
	if err != nil || p.Edits() || p.Position != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := st.AddSource(p.ID, []byte("no png"), "", true, Lineage{}); err == nil {
		t.Fatal("a source that is no PNG")
	}
	x, err := st.SourceFromImage(p.ID, src.ID, true)
	if err != nil || x.Size() != "64x32" || !x.Use.First || x.Lineage.Origin.Drip != src.ID || x.Name != "A cook. rev1" {
		t.Fatalf("%+v %v", x, err)
	}
	if res, err := st.Search("cook", 10); err != nil || len(res.Prompts) != 2 || !slices.ContainsFunc(res.Prompts, func(h SearchHit) bool { return h.ID == p.ID && h.Thumb == x.UUID }) {
		t.Errorf("its name is not found: %+v %v", res.Prompts, err)
	}
	// Its original may go.
	if _, err := st.DeleteImage(src.ID); err != nil || !there(st, x.File) {
		t.Fatal(err)
	}
	v, _, err := st.SaveText(p.ID, "Remove the spoon.", "edit", "")
	if err != nil || v.Number != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	res := Image{PromptID: p.ID, RevisionID: v.ID, Origin: "edit", Size: "64x32", Request: []byte("{}")}
	res.SourceID.Int64, res.SourceID.Valid = x.ID, true
	if err := st.AddImage(&res, grayPNG(t, 64, 32, 9)); err != nil {
		t.Fatal(err)
	}
	if o := res.Lineage.Origin; o == nil || o.Made != "start" || o.Drip != x.ID || o.From == nil || o.From.Drip != src.ID {
		t.Errorf("lineage %+v", o)
	}

	// The next edit changes the result: a copy of it, one however often.
	for range 2 {
		y, err := st.EditNext(p.ID, res.ID)
		if err != nil {
			t.Fatal(err)
		}
		if all, _ := st.Sources(p.ID); len(all) != 2 || all.First().ID != y.ID || all[0].Use.First {
			t.Fatalf("%+v", all)
		}
	}
	// It is an edit only while one is marked, and the tile knows which.
	edits := func(want bool, marks ...bool) {
		t.Helper()
		p, _ := st.Prompt(p.ID)
		ps, err := st.promptsWhere("p.id = ?", p.ID)
		if err != nil || p.Edits() != want || ps[0].Edits() != want || len(ps[0].Sources) != len(marks) {
			t.Fatalf("%v %+v %v", p.Edits(), ps, err)
		}
		for i, m := range marks {
			if x := ps[0].Sources[i]; x.Use.First != m || x.UUID == "" {
				t.Errorf("source %d: %+v", i, x)
			}
		}
	}
	edits(true, false, true)
	last, _ := st.Sources(p.ID)
	if err := st.SetUse(last[1].ID, Use{}); err != nil {
		t.Fatal(err)
	}
	edits(false, false, false)
	// And the first one again.
	if err := st.SetUse(x.ID, Use{First: true}); err != nil {
		t.Fatal(err)
	}

	// An edit can be made from both, in their order; Undo of a delete below leaves only the first.
	if err := st.SetUse(last[1].ID, Use{First: true}); err != nil {
		t.Fatal(err)
	}
	edits(true, true, true)
	if all, _ := st.Sources(p.ID); len(all.Marked()) != 2 || all.Marked()[0].ID != x.ID {
		t.Errorf("%+v", all)
	}
	if err := st.SetUse(last[1].ID, Use{}); err != nil {
		t.Fatal(err)
	}

	// Deleting a source leaves its results, and Undo brings all back.
	d, err := st.DeleteSource(x.ID)
	if err != nil || there(st, x.File) {
		t.Fatal(err)
	}
	if img, _ := st.Image(res.ID); img.SourceID.Valid || img.Lineage.Origin.UUID != x.UUID {
		t.Errorf("%+v", img)
	}
	if all, _ := st.Sources(p.ID); all.First() != nil {
		t.Error("another one is marked by itself")
	}
	if err := st.UndoSource(d); err != nil {
		t.Fatal(err)
	}
	all, _ := st.Sources(p.ID)
	if img, _ := st.Image(res.ID); img.SourceID.Int64 != x.ID || !there(st, x.File) || len(all) != 2 || all[0].ID != x.ID || all.First().ID != x.ID {
		t.Errorf("%+v %+v", img, all)
	}

	// A copy has its own files, and the text as rev1.
	cp, err := st.CopyPrompt(p.ID)
	if err != nil || !cp.Edits() {
		t.Fatal(cp, err)
	}
	if v, _ := st.LatestRevision(cp.ID); v.Number != 1 || v.Text != "Remove the spoon." {
		t.Fatalf("%+v", v)
	}
	ca, err := st.Sources(cp.ID)
	if err != nil || len(ca) != 2 || ca.First() == nil || ca.First().ID != ca[0].ID || ca[0].File == x.File || ca[0].Lineage.Origin.From.Drip != src.ID {
		t.Fatalf("%+v %v", ca, err)
	}
	if ims, _ := st.Images(cp.ID); len(ims) != 0 {
		t.Fatalf("%d images", len(ims))
	}
	if err := st.DeletePrompt(p.ID); err != nil {
		t.Fatal(err)
	}
	if there(st, x.File) || there(st, "sources/"+itoa(p.ID)) || !there(st, ca[0].File) {
		t.Fatal("wrong files are left")
	}
	if err := st.DeleteFolder(f.ID); err != nil || there(st, ca[0].File) {
		t.Fatal(err)
	}
	if r, err := Examine(st.Dir, func(string) bool { return true }); err != nil || len(r.Problems) != 0 {
		t.Errorf("%+v %v", r, err)
	}
}

func TestSourceOrder(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreatePromptFor(f.ID, MediaVideo)
	var ids []int64
	for _, n := range []string{"a", "b", "c"} {
		x, err := st.AddSource(p.ID, grayPNG(t, 8, 8, 1), n, false, Lineage{})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, x.ID)
	}
	all, _ := st.Sources(p.ID)
	if all.First() == nil || all.First().Name != "a" || all.Last() != nil {
		t.Errorf("only the first is marked by itself: %+v", all)
	}
	order := func(want ...string) {
		t.Helper()
		if all, _ := st.Sources(p.ID); !slices.Equal(srcNames(all), want) {
			t.Errorf("%v, want %v", srcNames(all), want)
		}
	}
	for _, m := range []struct {
		id    int64
		index int
		want  []string
	}{{ids[2], 0, []string{"c", "a", "b"}}, {ids[2], 1, []string{"a", "c", "b"}}, {ids[0], 9, []string{"c", "b", "a"}}} {
		if err := st.MoveSource(m.id, m.index); err != nil {
			t.Fatal(err)
		}
		order(m.want...)
	}
	before, _ := st.Stamp()
	d, err := st.DeleteSource(ids[1])
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := st.Stamp(); after == before {
		t.Error("no page would notice")
	}
	order("c", "a")
	if err := st.UndoSource(d); err != nil {
		t.Fatal(err)
	}
	order("c", "b", "a")
	st.SetUse(ids[1], Use{Off: true})
	if all, _ := st.Sources(p.ID); !slices.Equal(srcNames(all.On()), []string{"c", "a"}) {
		t.Errorf("%v", srcNames(all.On()))
	}
}

// Frame finds the video that something goes on from, over copies of its frame.
func TestOriginFrame(t *testing.T) {
	video := &Origin{Drip: 7, Media: MediaVideo, Made: "generate"}
	frame := &Origin{Drip: 8, Media: MediaImage, Made: "start", At: 40, From: video}
	for _, c := range []struct {
		o     *Origin
		video int64
		at    int
	}{{nil, 0, 0}, {video, 7, 0}, {frame, 7, 40}, {&Origin{Drip: 9, Made: "start", From: frame}, 7, 40},
		{&Origin{Made: "start"}, 0, 0}, {&Origin{Made: "start", From: &Origin{Drip: 3, Media: MediaImage, Made: "edit", From: frame}}, 0, 0}} {
		if v, at := c.o.Frame(); v != c.video || at != c.at {
			t.Errorf("%+v: %d %d", c.o, v, at)
		}
	}
	if _, err := openTest(t).SourceOrigin(1); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}
