package store

import (
	"strings"
	"testing"
)

func TestFTSQuery(t *testing.T) {
	for in, want := range map[string]string{
		"":                  "",
		"  ":                "",
		"racc":              `"racc"*`,
		"raccoon chef":      `"raccoon" "chef"*`,
		"raccoon chef ":     `"raccoon" "chef"`,
		`"red hat" chef`:    `"red hat" "chef"*`,
		`"red hat`:          `"red hat"`,
		`a"b`:               `"a" "b"`,
		`NEAR( - * : ^ AND`: `"NEAR(" "AND"*`,
		`x" OR "y`:          `"x" " OR " "y"*`,
		`it's`:              `"it's"*`,
		`"" chef`:           `"chef"*`,
		`""quoted""`:        `"quoted"`,
		"-- ** ::":          "",
		"čaj":               `"čaj"*`,
		"raccoon\tchef\n":   `"raccoon" "chef"`,
	} {
		if got := ftsQuery(in); got != want {
			t.Errorf("ftsQuery(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestSearch(t *testing.T) {
	st := openTest(t)
	up, _ := st.CreateFolder(0, "Animals")
	f, _ := st.CreateFolder(up.ID, "Raccoons")
	p, v1, _ := newPrompt(st, f.ID, "A raccoon chef in a tiny kitchen")
	v2, _ := st.AddRevision(p.ID, "A raccoon chef, café, <b>bold</b>", "edit", "")
	st.AddRevision(p.ID, "A sleeping cat", "ai", "Make it purple")
	img := addTestImage(t, st, p, v1)
	other, _, _ := newPrompt(st, f.ID, "Dog on a bike")
	st.UpdatePrompt(other.ID, "Chef's dog")
	st.CreateCollection(f.ID, "Chef stories")
	st.CreateArchive(f.ID, "Kitchen photos")

	search := func(q string) SearchResults {
		t.Helper()
		r, err := st.Search(q, 100)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		return r
	}

	// Two revisions match: one row, the better match first, the other counted.
	r := search("raccoon chef")
	if len(r.Prompts) != 1 || r.Prompts[0].ID != p.ID {
		t.Fatalf("%+v", r.Prompts)
	}
	h := r.Prompts[0]
	if len(h.Others) != 1 || h.Path != "Animals/Raccoons" || h.Title != "A sleeping cat" || h.Thumb != img.UUID {
		t.Errorf("%+v", h)
	}
	if h.RevisionID == v1.ID && h.ImageID != img.ID || h.RevisionID == v2.ID && h.ImageID != 0 {
		t.Errorf("image of the revision: %+v", h)
	}
	if !strings.Contains(h.Snippet, MarkOn+"raccoon"+MarkOff) {
		t.Errorf("snippet %q", h.Snippet)
	}
	// The title alone: its snippet.
	if r := search("chef dog"); len(r.Prompts) != 1 {
		t.Errorf("title %+v", r.Prompts)
	} else if d := r.Prompts[0]; d.ID != other.ID || d.RevisionID != 0 || !strings.Contains(d.Snippet, MarkOn+"Chef"+MarkOff) || d.Title != "Chef's dog" {
		t.Errorf("%+v", d)
	}
	if len(r.Collections) != 0 || len(r.Archives) != 0 {
		t.Errorf("all words must match: %+v", r)
	}

	// What Ask AI was asked: the note of a revision.
	if r := search("purple"); len(r.Prompts) != 1 || !r.Prompts[0].InNote || r.Prompts[0].Number != 3 || r.Prompts[0].Snippet != "Make it "+MarkOn+"purple"+MarkOff {
		t.Errorf("note %+v", r.Prompts)
	}

	// Prefix, diacritics, a phrase, names of places.
	if r := search("racc"); len(r.Prompts) != 1 {
		t.Errorf("prefix %+v", r)
	}
	if r := search("cafe"); len(r.Prompts) != 1 || r.Prompts[0].RevisionID != v2.ID {
		t.Errorf("diacritics %+v", r)
	}
	if r := search(`"chef in a"`); len(r.Prompts) != 1 || r.Prompts[0].RevisionID != v1.ID {
		t.Errorf("phrase %+v", r)
	}
	if r := search("chef"); len(r.Collections) != 1 || r.Collections[0].Title != "Chef stories" || r.Collections[0].Path != "Animals/Raccoons" {
		t.Errorf("collection %+v", r.Collections)
	}
	if r := search("kitchen"); len(r.Archives) != 1 || len(r.Prompts) != 1 {
		t.Errorf("archive %+v", r)
	}
	if r := search("raccoons"); len(r.Folders) != 1 || r.Folders[0].ID != f.ID || r.Folders[0].Path != "Animals" {
		t.Errorf("folder %+v", r.Folders)
	}

	// Nothing typed is syntax.
	for _, q := range []string{`"`, `*`, `NEAR(`, `-`, `:`, `a OR`, `"unclosed`, `^x`, `x:y`, `(`, `AND`} {
		search(q)
	}

	// Renamed: only the new name. Deleted: gone.
	st.UpdateFolder(f.ID, "Badgers", "")
	if r := search("raccoons"); len(r.Folders) != 0 {
		t.Errorf("old name %+v", r.Folders)
	}
	if r := search("badgers"); len(r.Folders) != 1 {
		t.Errorf("new name %+v", r.Folders)
	}
	if err := st.DeletePrompt(p.ID); err != nil {
		t.Fatal(err)
	}
	if r := search("raccoon"); len(r.Prompts) != 0 {
		t.Errorf("deleted %+v", r.Prompts)
	}
	if r := search("purple"); len(r.Prompts) != 0 {
		t.Errorf("deleted note %+v", r.Prompts)
	}
}

func TestFindUUID(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, v, _ := newPrompt(st, f.ID, "one")
	img := addTestImage(t, st, p, v)
	a, _ := st.CreateArchive(f.ID, "a")
	af, err := st.AddArchiveFile(a.ID, testPNG(t, 8, 8), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.FindUUID("raccoon"); ok {
		t.Error("no uuid")
	}
	if found, ok, err := st.FindUUID("images/20261221/" + strings.ToUpper(img.UUID) + ".thumb.jpg"); !ok || err != nil || found.Image == nil || found.Image.ID != img.ID {
		t.Errorf("image %+v %v %v", found, ok, err)
	}
	if found, ok, err := st.FindUUID(af.UUID + ".png"); !ok || err != nil || found.Archive == nil || found.Archive.ID != af.ID {
		t.Errorf("archive %+v %v %v", found, ok, err)
	}
	if found, ok, err := st.FindUUID("01234567-89ab-7def-8123-456789abcdef"); !ok || err != nil || found.Image != nil || found.Archive != nil {
		t.Errorf("unknown %+v %v %v", found, ok, err)
	}
}
