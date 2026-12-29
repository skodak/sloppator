package store

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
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
	if _, err := st.AddSource(p.Part, []byte("no png"), "", 0, Lineage{}); err == nil {
		t.Fatal("a source that is no PNG")
	}
	x, err := st.SourceFromImage(p.Part, src.ID, 0)
	if err != nil || x.Size() != "64x32" || !x.Used() || x.Lineage.Origin.Drip != src.ID || x.Name != "A cook. rev1" {
		t.Fatalf("%+v %v", x, err)
	}
	if res, err := st.Search("cook", 10); err != nil || len(res.Prompts) != 2 || !slices.ContainsFunc(res.Prompts, func(h SearchHit) bool { return h.ID == p.ID && h.Thumb == x.UUID }) {
		t.Errorf("its name is not found: %+v %v", res.Prompts, err)
	}
	// Its original may go.
	if _, err := st.DeleteImage(src.ID); err != nil || !there(st, x.File) {
		t.Fatal(err)
	}
	v, _, err := st.SaveText(p.Part, "Remove the spoon.", "edit", "")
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
		y, err := st.EditNext(p.Part, res.ID)
		if err != nil {
			t.Fatal(err)
		}
		if all, _ := st.Sources(p.Part); len(all) != 2 || all.First().ID != y.ID || all[0].Used() {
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
			if x := ps[0].Sources[i]; x.Used() != m || x.UUID == "" {
				t.Errorf("source %d: %+v", i, x)
			}
		}
	}
	edits(true, false, true)
	last, _ := st.Sources(p.Part)
	if err := st.SetUse(p.Part, last[1].ID, Use{}); err != nil {
		t.Fatal(err)
	}
	edits(false, false, false)
	// And the first one again.
	if err := st.SetUse(p.Part, x.ID, Use{As: AsPicture}); err != nil {
		t.Fatal(err)
	}

	// An edit can be made from both, in their order; Undo of a delete below leaves only the first.
	if err := st.SetUse(p.Part, last[1].ID, Use{As: AsPicture}); err != nil {
		t.Fatal(err)
	}
	edits(true, true, true)
	if all, _ := st.Sources(p.Part); len(all.Pictures()) != 2 || all.Pictures()[0].ID != x.ID {
		t.Errorf("%+v", all)
	}
	if err := st.SetUse(p.Part, last[1].ID, Use{}); err != nil {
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
	if all, _ := st.Sources(p.Part); all.First() != nil {
		t.Error("another one is marked by itself")
	}
	if err := st.UndoSource(d); err != nil {
		t.Fatal(err)
	}
	all, _ := st.Sources(p.Part)
	if img, _ := st.Image(res.ID); img.SourceID.Int64 != x.ID || !there(st, x.File) || len(all) != 2 || all[0].ID != x.ID || all.First().ID != x.ID {
		t.Errorf("%+v %+v", img, all)
	}

	// A copy has its own files, and the text as rev1.
	cp, err := st.CopyPrompt(p.ID)
	if err != nil || !cp.Edits() {
		t.Fatal(cp, err)
	}
	if v, _ := st.LatestRevision(cp.Part); v.Number != 1 || v.Text != "Remove the spoon." {
		t.Fatalf("%+v", v)
	}
	ca, err := st.Sources(cp.Part)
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
		x, err := st.AddSource(p.Part, grayPNG(t, 8, 8, 1), n, 0, Lineage{})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, x.ID)
	}
	all, _ := st.Sources(p.Part)
	if len(all.Used()) != 3 || all.First().Name != "a" || all.Last().Name != "b" {
		t.Errorf("what is added is used: %+v", all)
	}
	order := func(want ...string) {
		t.Helper()
		if all, _ := st.Sources(p.Part); !slices.Equal(srcNames(all), want) {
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
	st.SetUse(p.Part, ids[1], Use{})
	if all, _ := st.Sources(p.Part); !slices.Equal(srcNames(all.Used()), []string{"c", "a"}) {
		t.Errorf("%v", srcNames(all.Used()))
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

// Two copies of one image are two sources, and only "Edit this one next" takes the one that is there.
func TestSameSourceTwice(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "A possum.")
	img := drawn(t, st, p.ID, v.ID, "generate")
	for n := range 3 {
		if x, err := st.SourceFromImage(p.Part, img.ID, 0); err != nil || x.Position != n {
			t.Fatalf("%+v %v", x, err)
		}
	}
	y, err := st.EditNext(p.Part, img.ID)
	all, _ := st.Sources(p.Part)
	if err != nil || len(all) != 3 || y.ID != all[0].ID || len(all.Used()) != 1 {
		t.Errorf("%+v %+v %v", y, all, err)
	}
}

func TestEmptyPlace(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreatePromptFor(f.ID, MediaVideo)
	add := func(name string, into int64) Source {
		t.Helper()
		x, err := st.AddSource(p.Part, grayPNG(t, 8, 8, 1), name, into, Lineage{})
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	empty, err := st.AddEmpty(p.Part)
	if err != nil || !empty.Empty() || empty.Use.As != AsPicture {
		t.Fatalf("%+v %v", empty, err)
	}
	add("tail", 0)
	all, _ := st.Sources(p.Part)
	if len(all) != 2 || all.First() != nil || all.Last() == nil || all.Last().Name != "tail" || all[0].ThumbURL() != "" {
		t.Fatalf("%+v", all)
	}

	// Deleted and back, and copied with its prompt.
	d, err := st.DeleteSource(empty.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UndoSource(d); err != nil {
		t.Fatal(err)
	}
	st.ForgetSource(d)
	cp, err := st.CopyPrompt(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []PartID{p.Part, cp.Part} {
		if all, _ = st.Sources(id); len(all) != 2 || !all[0].Empty() || all[0].Use.As != AsPicture || all[1].Empty() {
			t.Fatalf("%+v", all)
		}
	}
	if r, err := Examine(st.Dir, func(string) bool { return true }); err != nil || len(r.Problems) != 0 {
		t.Errorf("%+v %v", r, err)
	}

	// Filled it keeps place, id and mark; one that can only be a picture loses another mark.
	if x := add("head", empty.ID); x.ID != empty.ID || x.Position != 0 || x.Use.As != AsPicture || !there(st, x.File) {
		t.Errorf("%+v", x)
	}
	if _, err := st.AddSource(p.Part, grayPNG(t, 8, 8, 1), "again", empty.ID, Lineage{}); err == nil {
		t.Error("filled twice")
	}
	for as, want := range map[string]string{"": "", AsVideo: AsPicture} {
		e, _ := st.AddEmpty(p.Part)
		if err := st.SetUse(p.Part, e.ID, Use{As: as}); err != nil {
			t.Fatal(err)
		}
		if x := add("x", e.ID); x.Use.As != want {
			t.Errorf("%q became %q", as, x.Use.As)
		}
	}
	if err := st.SetUse(p.Part, empty.ID, Use{As: AsSound}); err == nil {
		t.Error("an image used as a sound")
	}
	if err := st.DeletePrompt(p.ID); err != nil || there(st, "sources/"+itoa(p.ID)) {
		t.Error(err)
	}
	if !there(st, all[1].File) {
		t.Error("the files of the copy are gone")
	}
}

// What the user calls a source: it outlives filling a place, copying, deleting and Undo, and search finds it.
func TestSourceLabels(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreatePromptFor(f.ID, MediaImage)
	check := func(id int64, label, title string) Source {
		t.Helper()
		x, err := st.Source(id)
		if err != nil || x.Label != label || x.Title() != title {
			t.Errorf("%+v %v, want %q %q", x, err, label, title)
		}
		return x
	}
	finds := func(q string, want int) {
		t.Helper()
		if r, err := st.Search(q, 10); err != nil || len(r.Prompts) != want {
			t.Errorf("%q: %+v %v", q, r.Prompts, err)
		}
	}
	e, _ := st.AddEmpty(p.Part)
	if err := st.LabelSource(e.ID, "  possum, side view "); err != nil {
		t.Fatal(err)
	}
	check(e.ID, "possum, side view", "possum, side view")
	finds("side view", 1)
	d, err := st.DeleteSource(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	finds("side view", 0)
	if err := st.UndoSource(d); err != nil {
		t.Fatal(err)
	}
	finds("side view", 1)
	if _, err := st.AddSource(p.Part, grayPNG(t, 8, 8, 1), "kawasaki.png", e.ID, Lineage{}); err != nil {
		t.Fatal(err)
	}
	check(e.ID, "possum, side view", "possum, side view")
	finds("side view", 1)
	finds("kawasaki", 1)
	cp, err := st.CopyPrompt(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	all, _ := st.Sources(cp.Part)
	check(all[0].ID, "possum, side view", "possum, side view")
	if r, err := Examine(st.Dir, func(string) bool { return true }); err != nil || len(r.Problems) != 0 {
		t.Errorf("%+v %v", r, err)
	}

	// Without one it has its first name again.
	for _, s := range []string{"", "kawasaki.png"} {
		if err := st.LabelSource(e.ID, s); err != nil {
			t.Fatal(err)
		}
		check(e.ID, "", "kawasaki.png")
	}
	if err := st.LabelSource(e.ID, strings.Repeat("x", 201)); err == nil {
		t.Error("too long")
	}

	// To an archive and back: a name that was given there is one, not one it has by itself.
	a, _ := st.CreateArchive(f.ID, "a")
	for name, label := range map[string]string{"the hero": "the hero", "Possum rev12": "", "": ""} {
		it, err := st.AddArchiveFile(a.ID, grayPNG(t, 8, 8, 1), name, 0)
		if err != nil {
			t.Fatal(err)
		}
		x, err := st.SourceFromItem(p.Part, it.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		check(x.ID, label, name)
	}
	_ = st.LabelSource(e.ID, "bike")
	if it, err := st.CopySourceToArchive(a.ID, e.ID); err != nil || it.Name != "bike" {
		t.Errorf("%+v %v", it, err)
	}
}

// A source is replaced: the new one takes its place, mark and label, and Undo brings the old one back.
func TestReplaceSource(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreatePromptFor(f.ID, MediaImage)
	add := func(name string) func(PartID) (Source, error) {
		return func(id PartID) (Source, error) { return st.AddSource(id, grayPNG(t, 8, 8, 1), name, 0, Lineage{}) }
	}
	names := func(want string) Sources {
		t.Helper()
		all, _ := st.Sources(p.Part)
		var got []string
		for _, x := range all {
			n := x.Title()
			if x.Used() {
				n += "+"
			}
			got = append(got, n)
			if !there(st, x.File) {
				t.Errorf("%s has no file", n)
			}
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s, want %s", s, want)
		}
		return all
	}
	a, _ := add("a")(p.Part)
	add("b")(p.Part)
	add("c")(p.Part)
	_ = st.LabelSource(a.ID, "hero")
	b := names("hero+ b+ c+")[1]
	_ = st.SetUse(p.Part, b.ID, Use{})

	_, d1, err := st.ReplaceSource(p.Part, a.ID, add("x"))
	if err != nil {
		t.Fatal(err)
	}
	y, d2, err := st.ReplaceSource(p.Part, b.ID, add("y"))
	if err != nil {
		t.Fatal(err)
	}
	z, d3, err := st.ReplaceSource(p.Part, y.ID, add("z"))
	if err != nil {
		t.Fatal(err)
	}
	all := names("hero+ z c+")
	if all[0].Name != "x" || all[0].ID == a.ID || all[1].ID != z.ID {
		t.Errorf("%+v", all)
	}
	for _, d := range []*DeletedSource{d3, d2, d1} {
		if err := st.UndoSource(d); err != nil {
			t.Fatal(err)
		}
	}
	if all = names("hero+ b c+"); all[0].ID != a.ID || all[1].ID != b.ID {
		t.Errorf("%+v", all)
	}

	// What something was made from meanwhile stays, unused.
	x, d, err := st.ReplaceSource(p.Part, a.ID, add("x"))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := st.AddRevision(p.Part, "a hat", "edit", "")
	if _, err := st.Enqueue(LanePriority, []NewJob{{PromptID: p.ID, Params: map[string]int64{"revision_id": r.ID, "source_id": x.ID}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.UndoSource(d); err != nil {
		t.Fatal(err)
	}
	names("hero+ hero b c+")

	if _, _, err := st.ReplaceSource(p.Part, a.ID, func(PartID) (Source, error) { return Source{}, ErrNotFound }); err == nil {
		t.Error("replaced by nothing")
	}
	names("hero+ hero b c+")
	if r, err := Examine(st.Dir, func(string) bool { return true }); err != nil || len(r.Problems) != 0 {
		t.Errorf("%+v %v", r, err)
	}
}

// The star is that of the result a source is a copy of.
func TestStarredSources(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreatePromptFor(f.ID, MediaImage)
	r, _ := st.AddRevision(p.Part, "a possum", "edit", "")
	img := Image{PromptID: p.ID, RevisionID: r.ID, Media: MediaImage, Request: json.RawMessage(`{}`)}
	if err := st.AddImage(&img, grayPNG(t, 8, 8, 1)); err != nil {
		t.Fatal(err)
	}
	x, err := st.SourceFromImage(p.Part, img.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	st.AddSource(p.Part, grayPNG(t, 8, 8, 1), "a file", 0, Lineage{})
	for _, on := range []bool{true, false} {
		if err := st.SetFavorite(img.ID, on); err != nil {
			t.Fatal(err)
		}
		if got, err := st.StarredSources(p.ID); err != nil || got[x.ID] != on || len(got) > 1 {
			t.Errorf("%v: %v %v", on, got, err)
		}
	}
}
