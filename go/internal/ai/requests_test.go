package ai

import (
	"os"
	"strings"
	"testing"
)

func TestRequests(t *testing.T) {
	all, err := ParseRequests(BuiltinRequests())
	if err != nil || len(all.Prompts) != 10 || len(all.Edits) != 6 {
		t.Fatalf("built-in: %d %d %v", len(all.Prompts), len(all.Edits), err)
	}
	for _, r := range all.Prompts {
		if r.Text == r.Name || Title(r.Text) == r.Text {
			t.Errorf("%q needs a title line and a text", r.Name)
		}
	}
	// The first form, without types: all for prompts, and the texts stay.
	old := "\r\n# One\r\n\r\nDo it.\r\n### kept\r\n#1 more\r\n\r\n##Two\r\n"
	got, err := ParseRequests(old)
	if err != nil || len(got.Prompts) != 2 || len(got.Edits) != 0 || got.Prompts[0] != (Ready{"One", "Do it.\n### kept\n#1 more"}) || got.Prompts[1] != (Ready{"Two", "Two"}) {
		t.Errorf("%q %v", got, err)
	}
	if s := TypedRequests(old); s != "# Prompts\n\n\n## One\n\nDo it.\n### kept\n#1 more\n\n## Two\n" || TypedRequests(s) != s {
		t.Errorf("%q", s)
	}
	got, err = ParseRequests("# edits\n## Up\nBigger.\n\n# Prompts\n## Night\n# Edits\n## Side\nWider.\n")
	if err != nil || len(got.Edits) != 2 || got.Edits[0] != (Ready{"Up", "Bigger."}) || got.Edits[1] != (Ready{"Side", "Wider."}) || len(got.Prompts) != 1 || got.Prompts[0].Text != "Night" {
		t.Errorf("%q %v", got, err)
	}
	for bad, want := range map[string]string{"text first\n# One": "line 1: every", "# \ntext": "line 1: the name", "#\ntext": "line 1: the name", "## \ntext": "line 1: the name",
		"# Edit\n## Up\n# Prompts": "line 1: # is only", "## Up\n# Edits": "line 1: \"# Prompts\"", "# Edits\nUp": "line 2: every", "# Edits\n##": "line 2: the name"} {
		if _, err := ParseRequests(bad); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if got, err := ParseRequests("# Edits\n"); err != nil || len(got.Edits) != 0 {
		t.Error(got, err)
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
	if s, _ := OwnRequests(dir); s != "# Prompts\n\n## Night\nAt night." {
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
