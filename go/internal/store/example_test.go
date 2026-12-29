package store

import "testing"

func TestExample(t *testing.T) {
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
	if err := st.AddExample(); err != nil {
		t.Fatal(err)
	}
	p, ok, err := st.StartPrompt()
	if !ok || err != nil || p.Title != "Sloppator bathing" {
		t.Fatalf("%+v %v %v", p, ok, err)
	}
	if path, _ := st.FolderPath(p.FolderID); path != "Experiments" {
		t.Errorf("in %q", path)
	}
	if v, err := st.LatestRevision(p.Part); err != nil || v.Text != ExampleText || v.Number != 1 {
		t.Errorf("%+v %v", v, err)
	}
	all, err := st.Prompts(p.FolderID)
	if err != nil || len(all) != 1 {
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
