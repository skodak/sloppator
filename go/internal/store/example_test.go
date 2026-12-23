package store

import "testing"

func TestExamples(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !st.New {
		t.Error("a new database is not New")
	}
	if _, ok, err := st.StartPrompt(); ok || err != nil {
		t.Errorf("empty stash: %v %v", ok, err)
	}
	if err := st.AddExamples(); err != nil {
		t.Fatal(err)
	}
	p, ok, err := st.StartPrompt()
	if !ok || err != nil || p.Title != "Sloppator bathing" {
		t.Fatalf("%+v %v %v", p, ok, err)
	}
	if path, _ := st.FolderPath(p.FolderID); path != "Experiments" {
		t.Errorf("in %q", path)
	}
	if v, err := st.LatestRevision(p.ID); err != nil || v.Text != exampleText || v.Number != 1 {
		t.Errorf("%+v %v", v, err)
	}
	all, err := st.Prompts(p.FolderID)
	if err != nil || len(all) != 3 || all[1].Latest.Text != contradictionText || all[2].Latest.Number != 0 {
		t.Errorf("%+v %v", all, err)
	}
	st.Close()

	if st, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.New {
		t.Error("an opened database is New again: a deleted example would come back")
	}
}
