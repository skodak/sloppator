package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExamine(t *testing.T) {
	st := openTest(t)
	up, _ := st.CreateFolder(0, "A")
	f, _ := st.CreateFolder(up.ID, "B")
	p, v, _ := newPrompt(st, f.ID, "one")
	var imgs []Image
	for range 4 {
		imgs = append(imgs, addTestImage(t, st, p, v))
	}
	look := func() []string {
		t.Helper()
		r, err := Examine(st.Dir, func(name string) bool { return name == "default" })
		if err != nil {
			t.Fatal(err)
		}
		return r.Problems
	}
	if got := look(); len(got) != 0 {
		t.Fatalf("healthy stash: %q", got)
	}

	abs := func(i int) string { return filepath.Join(st.Dir, imgs[i].File) }
	os.Remove(abs(0))
	os.Remove(ThumbFile(abs(1)))
	os.WriteFile(abs(2), []byte("no"), 0o600)
	stray := filepath.Join(filepath.Dir(abs(0)), "stray.png")
	os.WriteFile(stray, nil, 0o600)
	os.WriteFile(filepath.Join(filepath.Dir(stray), "new.png"), nil, 0o600) // may be being saved
	old := time.Now().Add(-time.Hour)
	os.Chtimes(stray, old, old)
	st.Enqueue(LanePriority, []NewJob{
		{PromptID: p.ID, Params: map[string]any{"source_drip_id": 999}},
		{PromptID: p.ID, Params: map[string]any{"revision_id": 999, "preset_name": "lost"}},
		{PromptID: p.ID, Params: map[string]any{"last_drip_id": 999}},
	})
	st.SetPromptPreset(p.ID, "gone")
	c := st.DB
	c.SetMaxOpenConns(1)
	for _, q := range []string{`PRAGMA foreign_keys = OFF`,
		`UPDATE drips SET source_drip_id = 777 WHERE id = 4`,
		`UPDATE folders SET parent_id = 2 WHERE id = 1`,
		`DELETE FROM search WHERE kind = 'revision'`,
		`INSERT INTO search (kind, ref_id, text) VALUES ('title', 999, 'gone')`,
		`UPDATE prompt_revisions SET source = 'magic'`,
		`UPDATE drips SET media = '' WHERE id = 4`} {
		if _, err := c.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	got := look()
	all := strings.Join(got, "\n")
	for _, want := range []string{imgs[0].File + " is missing", ThumbFile(imgs[1].File) + " is missing",
		imgs[2].File + " cannot be read", "stray.png belongs to no prompt", "drips row 4 points at a missing row of drips",
		"folder #1 A is inside itself", "folder #2 B is inside itself", "job #1: the image", "job #3: the image its video is to end with", "job #2: its revision",
		`prompt #1 uses the model preset "gone"`, `job #2 uses the model preset "lost"`,
		"search: 1 title rows of deleted things", "search: 1 revisions not in the index",
		`prompt_revisions.source: 1 × "magic"`, `drips.media: 1 × ""`} {
		if !strings.Contains(all, want) {
			t.Errorf("not reported: %s", want)
		}
	}
	if len(got) != 16 {
		t.Errorf("%d problems:\n%s", len(got), all)
	}

	if _, err := Examine(t.TempDir(), nil); err == nil {
		t.Error("an empty folder passed")
	}
}

func TestDeleteImageJobs(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "F")
	p, v, _ := newPrompt(st, f.ID, "one")
	other := addTestImage(t, st, p, v)
	src := addTestImage(t, st, p, v)
	from := func(img Image) NewJob {
		return NewJob{PromptID: p.ID, Params: map[string]any{"source_drip_id": img.ID, "origin": "redraw"}}
	}
	ids, err := st.Enqueue(LanePriority, []NewJob{from(src), from(other), from(src), from(src)})
	if err != nil {
		t.Fatal(err)
	}
	st.StartJob(ids[0])
	st.CancelJobs([]int64{ids[3]})
	d, err := st.DeleteImage(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if q, _ := st.QueuedJobs(); len(q) != 1 || q[0].ID != ids[1] {
		t.Errorf("waiting after the delete: %+v", q)
	}
	if _, err := st.Job(ids[3]); err != ErrNotFound {
		t.Errorf("a cancelled job can still be sent again: %v", err)
	}

	// The running job saves its image, with no source; the deleted id stays free.
	made := Image{PromptID: p.ID, RevisionID: v.ID, Origin: "redraw", Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "8x8"}
	made.JobID.Int64, made.JobID.Valid = ids[0], true
	made.SourceImageID.Int64, made.SourceImageID.Valid = src.ID, true
	if err := st.AddImage(&made, testPNG(t, 8, 8)); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Image(made.ID); got.SourceImageID.Valid || made.ID == src.ID {
		t.Errorf("saved as %d from %+v", made.ID, got.SourceImageID)
	}

	if err := st.UndoDelete(d); err != nil {
		t.Fatal(err)
	}
	back, err := st.ImageByUUID(src.UUID)
	if err != nil || back.ID != src.ID {
		t.Fatalf("restored %+v %v", back, err)
	}
	q, _ := st.QueuedJobs()
	if len(q) != 2 || !strings.Contains(string(q[1].Params), `"source_drip_id":`+itoa(back.ID)) {
		t.Errorf("waiting after undo: %+v", q)
	}
}
