package ai

import (
	"os"
	"testing"
)

func TestRequests(t *testing.T) {
	all, err := ParseRequests(BuiltinRequests())
	if err != nil || len(all) != 5 {
		t.Fatalf("built-in: %d %v", len(all), err)
	}
	for _, r := range all {
		if r.Text == r.Name || Title(r.Text) == r.Text {
			t.Errorf("%q needs a title line and a text", r.Name)
		}
	}
	got, err := ParseRequests("\r\n# One\r\n\r\nDo it.\r\n### kept\r\n#1 more\r\n\r\n##Two\r\n")
	if err != nil || len(got) != 2 || got[0] != (Ready{"One", "Do it.\n### kept\n#1 more"}) || got[1] != (Ready{"Two", "Two"}) {
		t.Errorf("%q %v", got, err)
	}
	for _, bad := range []string{"text first\n# One", "# \ntext", "#\ntext", "## \ntext"} {
		if _, err := ParseRequests(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}

	dir := t.TempDir() + "/instructions"
	if s, err := OwnRequests(dir); s != "" || err != nil {
		t.Errorf("none yet: %q %v", s, err)
	}
	if err := SaveOwnRequests(dir, "# Night\nAt night."); err != nil {
		t.Fatal(err)
	}
	if err := SaveOwnRequests(dir, "no heading"); err == nil {
		t.Error("a broken text was saved")
	}
	if s, _ := OwnRequests(dir); s != "# Night\nAt night." {
		t.Errorf("own: %q", s)
	}
	if _, err := os.Stat(dir + "/requests.md.tmp"); err == nil {
		t.Error("the temporary file stayed")
	}
	for in, want := range map[string]string{"at night": "at night", "Add it.": "Add it.", "Add detail.\nWhere": "Add detail"} {
		if got := Title(in); got != want {
			t.Errorf("Title(%q) = %q", in, got)
		}
	}
}
