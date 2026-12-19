package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func names(t *testing.T, st *Store, parent int64) []string {
	t.Helper()
	fs, err := st.ChildFolders(parent)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range fs {
		out = append(out, f.Name)
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFolderEditing(t *testing.T) {
	st := openTest(t)
	a, _ := st.CreateFolder(0, "A")
	b, _ := st.CreateFolder(0, "B")
	c, _ := st.CreateFolder(0, "C")
	if _, err := st.CreateFolder(0, "a"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate name: %v", err)
	}
	if _, err := st.CreateFolder(0, "bad name"); !errors.Is(err, ErrBadName) {
		t.Errorf("bad name: %v", err)
	}
	if _, err := st.CreateFolder(999, "X"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing parent: %v", err)
	}

	// Reorder: C first.
	if err := st.MoveFolder(c.ID, 0, 0); err != nil {
		t.Fatal(err)
	}
	if got := names(t, st, 0); !eq(got, []string{"C", "A", "B"}) {
		t.Errorf("order %v", got)
	}
	// Move B into A, then A into B is a cycle.
	if err := st.MoveFolder(b.ID, a.ID, 5); err != nil {
		t.Fatal(err)
	}
	if got := names(t, st, a.ID); !eq(got, []string{"B"}) {
		t.Errorf("A has %v", got)
	}
	if err := st.MoveFolder(a.ID, b.ID, 0); err == nil {
		t.Error("moved a folder into its own child")
	}
	if err := st.MoveFolder(a.ID, a.ID, 0); err == nil {
		t.Error("moved a folder into itself")
	}
	// Rename keeps case-only changes; clashes are refused.
	if err := st.UpdateFolder(a.ID, "a", "qwen"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateFolder(a.ID, "C", ""); !errors.Is(err, ErrNameTaken) {
		t.Errorf("rename clash: %v", err)
	}
	f, _ := st.Folder(a.ID)
	if f.Name != "a" || f.ConfigName.String != "qwen" {
		t.Errorf("updated %+v", f)
	}
	// Moving into a folder with a same-named child is refused.
	st.CreateFolder(c.ID, "B")
	if err := st.MoveFolder(b.ID, c.ID, 0); !errors.Is(err, ErrNameTaken) {
		t.Errorf("move clash: %v", err)
	}
}

func addTestImage(t *testing.T, st *Store, p Prompt, v Version) Image {
	t.Helper()
	img := &Image{PromptID: p.ID, VersionID: v.ID, Prompt: "x", Request: []byte(`{}`), ConfigName: "default", Size: "8x8"}
	if err := st.AddImage(img, testPNG(t, 8, 8)); err != nil {
		t.Fatal(err)
	}
	return *img
}

func TestFolderDeleteAndCounts(t *testing.T) {
	st := openTest(t)
	top, _ := st.MakeFolderPath("Top/Sub")
	topF, _ := st.FolderByPath("Top")
	other, _ := st.MakeFolderPath("Other")
	p, v, _ := st.CreatePrompt(top.ID, "one", "edit")
	keep, kv, _ := st.CreatePrompt(other.ID, "two", "edit")
	img := addTestImage(t, st, p, v)
	kept := addTestImage(t, st, keep, kv)
	st.UpdatePrompt(p.ID, "", true)

	counts, err := st.AllFolderCounts()
	if err != nil {
		t.Fatal(err)
	}
	if counts[top.ID] != (FolderCounts{Unseen: 1, NeedsWork: 1}) || counts[topF.ID] != (FolderCounts{}) {
		t.Errorf("counts %v", counts)
	}
	c, _ := st.FolderContents(topF.ID)
	if c != (Contents{Folders: 1, Prompts: 1, Images: 1}) {
		t.Errorf("contents %+v", c)
	}
	if err := st.DeleteFolder(topF.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(st.Dir, img.File)); !os.IsNotExist(err) {
		t.Error("image file left behind")
	}
	if _, err := os.Stat(filepath.Join(st.Dir, kept.File)); err != nil {
		t.Error("other folder's image deleted")
	}
	var n int
	st.DB.QueryRow(`SELECT count(*) FROM search WHERE text IN ('one', 'Top', 'Sub', 'x')`).Scan(&n)
	if n != 1 { // only the kept image's "x"
		t.Errorf("search rows left: %d", n)
	}
}

func TestPromptEditing(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("F")
	g, _ := st.MakeFolderPath("G")
	p, err := st.CreateEmptyPrompt(f.ID)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := st.Prompts(f.ID)
	if len(list) != 1 || list[0].Latest.Number != 0 {
		t.Fatalf("empty prompt listed as %+v", list)
	}

	// Draft: dirty until saved; equal text clears it.
	if dirty, _ := st.SaveDraft(p.ID, "hello"); !dirty {
		t.Error("draft not dirty")
	}
	v1, created, err := st.SaveText(p.ID, "hello", "edit", "")
	if err != nil || !created || v1.Number != 1 {
		t.Fatalf("save: %+v %v %v", v1, created, err)
	}
	if _, created, _ := st.SaveText(p.ID, "hello", "edit", ""); created {
		t.Error("same text made a version")
	}
	if dirty, _ := st.SaveDraft(p.ID, "hello"); dirty {
		t.Error("draft equal to current is dirty")
	}
	if _, created, _ := st.SaveText(p.ID, "hello ", "edit", ""); !created {
		t.Error("whitespace change made no version")
	}
	pp, _ := st.Prompt(p.ID)
	if pp.DraftText.Valid {
		t.Error("draft not cleared")
	}

	// Copy lands right after the original, with the current text as v1.
	q, _, _ := st.CreatePrompt(f.ID, "last", "edit")
	cp, err := st.CopyPrompt(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	list, _ = st.Prompts(f.ID)
	if len(list) != 3 || list[0].ID != p.ID || list[1].ID != cp.ID || list[2].ID != q.ID {
		t.Fatalf("order after copy: %+v", list)
	}
	if list[1].Latest.Text != "hello " || list[1].Latest.Source != "copy" || list[1].Images != 0 {
		t.Errorf("copy %+v", list[1].Latest)
	}

	// Move to another folder, then reorder.
	if err := st.MovePrompt(q.ID, g.ID, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.MovePrompt(cp.ID, f.ID, 0); err != nil {
		t.Fatal(err)
	}
	list, _ = st.Prompts(f.ID)
	if len(list) != 2 || list[0].ID != cp.ID {
		t.Errorf("after moves: %+v", list)
	}

	vs, _ := st.Versions(p.ID)
	if len(vs) != 2 || vs[0].Number != 2 || vs[0].Created == "" {
		t.Errorf("versions %+v", vs)
	}
	img := addTestImage(t, st, Prompt{ID: p.ID}, vs[0])
	if err := st.DeletePrompt(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(st.Dir, img.File)); !os.IsNotExist(err) {
		t.Error("image file left behind")
	}
}

// One star per prompt: it picks the tile, moves when another image is
// starred, and an undone delete does not bring a second one back.
func TestStarPicksTile(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("F")
	p, v, _ := st.CreatePrompt(f.ID, "one", "edit")
	a := addTestImage(t, st, p, v)
	b := addTestImage(t, st, p, v)
	c := addTestImage(t, st, p, v)
	p2, v2, _ := st.CreatePrompt(f.ID, "two", "edit")
	other := addTestImage(t, st, p2, v2)
	tile := func(want Image, when string) {
		t.Helper()
		list, err := st.Prompts(f.ID)
		if err != nil || list[0].Thumb != want.UUID {
			t.Errorf("%s: tile %q, want %q (%v)", when, list[0].Thumb, want.UUID, err)
		}
	}
	star := func(img Image, on bool) {
		t.Helper()
		if err := st.SetFavorite(img.ID, on); err != nil {
			t.Fatal(err)
		}
	}
	star(other, true)
	tile(c, "no star")
	star(b, true)
	tile(b, "b starred")
	before, _ := st.Stamp()
	star(a, true) // older than b: the star still moves
	tile(a, "a starred")
	if after, _ := st.Stamp(); after == before {
		t.Error("moving the star does not change the stamp")
	}
	if img, _ := st.Image(b.ID); img.Favorite {
		t.Error("b kept its star")
	}
	if img, _ := st.Image(other.ID); !img.Favorite {
		t.Error("another prompt lost its star")
	}
	d, err := st.DeleteImage(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	star(b, true)
	if err := st.UndoDelete(d); err != nil {
		t.Fatal(err)
	}
	tile(b, "a restored after b was starred")
	if img, _ := st.Image(a.ID); img.Favorite {
		t.Error("the restored image brought a second star")
	}
	star(b, false)
	tile(c, "unstarred")
	if err := st.SetFavorite(9999, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing image: %v", err)
	}
}

func TestImageDeleteUndo(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("F")
	p, v, _ := st.CreatePrompt(f.ID, "one", "edit")
	a := addTestImage(t, st, p, v)
	b := addTestImage(t, st, p, v)
	st.DB.Exec(`UPDATE images SET source_image_id = ? WHERE id = ?`, a.ID, b.ID)
	st.SetFavorite(a.ID, true)

	list, _ := st.Prompts(f.ID)
	if list[0].Thumb != a.UUID || list[0].Unseen != 2 {
		t.Errorf("thumb should be the favorite: %+v", list[0])
	}
	d, err := st.DeleteImage(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Image(a.ID); !errors.Is(err, ErrNotFound) {
		t.Error("row still there")
	}
	if _, err := os.Stat(filepath.Join(st.Dir, a.File)); !os.IsNotExist(err) {
		t.Error("file still in place")
	}
	if err := st.UndoDelete(d); err != nil {
		t.Fatal(err)
	}
	back, err := st.Image(a.ID)
	if err != nil || back.UUID != a.UUID || !back.Favorite {
		t.Fatalf("restored %+v %v", back, err)
	}
	if _, err := os.Stat(ThumbFile(filepath.Join(st.Dir, a.File))); err != nil {
		t.Error("thumb not restored")
	}
	bb, _ := st.Image(b.ID)
	if bb.SourceImageID.Int64 != a.ID {
		t.Error("source link not restored")
	}
	if n, _ := st.MarkSeen(p.ID); n != 2 {
		t.Errorf("marked %d", n)
	}
	d, _ = st.DeleteImage(a.ID)
	st.ForgetDeleted(d)
	if err := st.UndoDelete(d); err == nil {
		t.Error("undo after forget")
	}
}

func TestDeleteVersion(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, v1, err := st.CreatePrompt(f.ID, "one", "edit")
	if err != nil {
		t.Fatal(err)
	}
	// The only version goes too: the prompt is empty, unsaved text stays.
	for _, draft := range []string{"", "unsaved"} {
		q, only, _ := st.CreatePrompt(f.ID, "only", "edit")
		st.SaveDraft(q.ID, draft)
		if _, err := st.DeleteVersion(only.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := st.LatestVersion(q.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("still there: %v", err)
		}
		if pr, err := st.Prompt(q.ID); err != nil || pr.DraftText.String != draft || pr.DraftText.Valid != (draft != "") {
			t.Errorf("draft %q: %+v %v", draft, pr.DraftText, err)
		}
		if v, _, err := st.SaveText(q.ID, "again", "edit", ""); err != nil || v.Number != 1 {
			t.Errorf("next: %+v %v", v, err)
		}
	}
	v2, _, _ := st.SaveText(p.ID, "two", "edit", "")
	v3, _, _ := st.SaveText(p.ID, "three", "edit", "")
	keep := addTestImage(t, st, p, v1)
	gone := addTestImage(t, st, p, v3)
	old, _ := st.Enqueue(LanePriority, []NewJob{{PromptID: p.ID, Params: map[string]int64{"version_id": v3.ID}}})
	st.CancelJob(old[0])
	st.Enqueue(LanePriority, []NewJob{{PromptID: p.ID, Params: map[string]int64{"version_id": v3.ID}}, {PromptID: p.ID, Params: map[string]int64{"version_id": v1.ID}}})
	if imgs, queued, _ := st.VersionContents(v3.ID); imgs != 1 || queued != 1 {
		t.Errorf("contents of v3: %d images, %d queued", imgs, queued)
	}
	st.SaveDraft(p.ID, "two")
	if _, err := st.DeleteVersion(v3.ID); err != nil {
		t.Fatal(err)
	}
	if cur, _ := st.LatestVersion(p.ID); cur.ID != v2.ID {
		t.Errorf("current = v%d, want v2", cur.Number)
	}
	if js, _ := st.QueuedJobs(); len(js) != 1 {
		t.Errorf("queued after delete: %d, want 1 (v1's)", len(js))
	}
	var left int
	st.DB.QueryRow(`SELECT count(*) FROM jobs WHERE json_extract(params, '$.version_id') = ?`, v3.ID).Scan(&left)
	if left != 0 {
		t.Errorf("%d jobs of v3 left (cancelled ones too must go)", left)
	}
	if _, err := st.Image(gone.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("v3's image: %v", err)
	}
	if _, err := os.Stat(filepath.Join(st.Dir, gone.File)); !os.IsNotExist(err) {
		t.Errorf("v3's file: %v", err)
	}
	if _, err := st.Image(keep.ID); err != nil {
		t.Errorf("v1's image: %v", err)
	}
	if pr, _ := st.Prompt(p.ID); pr.DraftText.Valid {
		t.Error("a draft equal to the new current version should be cleared")
	}
	// Numbers are kept; a new save continues after the highest left.
	if v, _, _ := st.SaveText(p.ID, "four", "edit", ""); v.Number != 3 {
		t.Errorf("next number %d", v.Number)
	}
}

func TestProposals(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := st.CreatePrompt(f.ID, "a cat", "edit")
	st.CreatePrompt(f.ID, "a dog", "edit")
	if _, err := st.GetProposal(p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("none yet: %v", err)
	}
	meta := ProposalMeta{Task: "improve", Request: "at night", BaseText: "a cat"}
	if err := st.SetProposal(p.ID, "a cat at night", meta); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetProposal(p.ID)
	if err != nil || got.Text != "a cat at night" || got.Meta != meta {
		t.Fatalf("%+v %v", got, err)
	}
	if ps, _ := st.Prompts(f.ID); !ps[0].Proposal.Valid || ps[1].Proposal.Valid {
		t.Errorf("list marks: %+v", ps)
	}
	st.ClearProposal(p.ID)
	if pr, _ := st.Prompt(p.ID); pr.Proposal.Valid {
		t.Error("cleared")
	}
}
