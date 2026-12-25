package ai

import (
	"os"
	"strings"
	"testing"
)

func TestRequests(t *testing.T) {
	all, err := ParseRequests(BuiltinRequests())
	if err != nil || len(all.Prompts) != 10 || len(all.Edits) != 6 || len(all.Songs) != 6 {
		t.Fatalf("built-in: %d %d %v", len(all.Prompts), len(all.Edits), err)
	}
	for _, r := range all.Prompts {
		if r.Text == r.Name || Title(r.Text) == r.Text {
			t.Errorf("%q needs a title line and a text", r.Name)
		}
	}
	got, err := ParseRequests("# edits\n## Up\nBigger.\n\n# Prompts\n## Night\n# Edits\n## Side\nWider.\n")
	if err != nil || len(got.Edits) != 2 || got.Edits[0] != (Ready{"Up", "Bigger."}) || got.Edits[1] != (Ready{"Side", "Wider."}) || len(got.Prompts) != 1 || got.Prompts[0].Text != "Night" {
		t.Errorf("%q %v", got, err)
	}
	for bad, want := range map[string]string{"text first\n# Prompts": "line 1: every", "# \ntext": "line 1: the name", "#\ntext": "line 1: the name", "## \ntext": "line 1: the name",
		"# Edit\n## Up\n# Prompts": "line 1: # is only", "# Old\ntext": "line 1: # is only", "## Up\n# Edits": "line 1: \"# Prompts\"", "# Edits\nUp": "line 2: every", "# Edits\n##": "line 2: the name"} {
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
	if err := SaveOwnRequests(dir, "# Prompts\n\n## Night\nAt night."); err != nil {
		t.Fatal(err)
	}
	if err := SaveOwnRequests(dir, "no heading"); err == nil {
		t.Error("a broken text was saved")
	}
	if s, _ := OwnRequests(dir); s != "# Prompts\n\n## Night\nAt night." {
		t.Errorf("own: %q", s)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("a temporary file stayed: %v", es)
	}
	for in, want := range map[string]string{"at night": "at night", "Add it.": "Add it.", "Add detail.\nWhere": "Add detail"} {
		if got := Title(in); got != want {
			t.Errorf("Title(%q) = %q", in, got)
		}
	}
}

func TestAddOwnRequest(t *testing.T) {
	for _, c := range []struct {
		md, text, want string
		edit           bool
	}{
		{"", "at night", "# Prompts\n\n## at night\nat night\n", false},
		{"# Prompts\n\n## A\na\n", "Add a hat.\nRed.", "# Prompts\n\n## A\na\n\n# Edits\n\n## Add a hat\nAdd a hat.\nRed.\n", true},
		{"# Prompts\n\n## A\na\n", "Rhyme more.", "# Prompts\n\n## A\na\n\n# Songs\n\n## Rhyme more.\nRhyme more.\n", false},
		{"# Edits\n\n## A\na\n\n# Prompts\n\n## B\nb", "c", "# Edits\n\n## A\na\n\n## c\nc\n\n# Prompts\n\n## B\nb\n", true},
	} {
		if got, err := AddOwnRequest(c.md, Spec{Edit: c.edit, Song: strings.HasPrefix(c.text, "Rhyme")}, c.text); err != nil || got != c.want {
			t.Errorf("%q + %q: %q %v", c.md, c.text, got, err)
		}
	}
	for _, c := range [][2]string{{"loose", "x"}, {"# Old\nold text", "c"}, {"", "do this\n## Trap\nand that"}, {"", "do\n# Edits\nx"}, {"# Prompts\n\n## A\na", "a"}} {
		if got, err := AddOwnRequest(c[0], Spec{}, c[1]); err == nil {
			t.Errorf("%q + %q: %q", c[0], c[1], got)
		}
	}
}
