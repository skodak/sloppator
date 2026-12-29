package store

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	// The ids of parts are no ids of prompts, so that a mix-up is seen.
	if _, err := st.DB.Exec(`INSERT INTO sqlite_sequence (name, seq) VALUES ('prompt_parts', 1000)`); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestOpenRefusesNewerDatabase(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`PRAGMA user_version = 999`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "newer sloppator") {
		t.Fatalf("want refusal, got %v", err)
	}
	// Reopening a current database is fine.
	dir2 := t.TempDir()
	for i := 0; i < 2; i++ {
		st, err := Open(dir2)
		if err != nil {
			t.Fatal(err)
		}
		st.Close()
	}
}

func TestFolders(t *testing.T) {
	st := openTest(t)
	root, _ := st.CreateFolder(0, "Rooftop")
	ch1, _ := st.CreateFolder(root.ID, "ch1")
	f, err := st.CreateFolder(ch1.ID, "p3")
	if err != nil {
		t.Fatal(err)
	}
	path, err := st.FolderPath(f.ID)
	if err != nil || path != "Rooftop/ch1/p3" {
		t.Fatalf("FolderPath = %q %v", path, err)
	}
	if _, err := st.FolderPath(999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	for _, bad := range []string{"", "/", "a/b", " x", "x ", "a\nb", "a\xff", strings.Repeat("ž", 65)} {
		if _, err := st.CreateFolder(0, bad); !errors.Is(err, ErrBadName) {
			t.Errorf("CreateFolder(%q): %v", bad, err)
		}
	}
	for _, good := range []string{"Můj komiks, 2. díl", "-x", "第一章", "?&#%<b>", strings.Repeat("ž", 64)} {
		if _, err := st.CreateFolder(0, good); err != nil {
			t.Errorf("CreateFolder(%q): %v", good, err)
		}
	}
	// Siblings keep creation order.
	st.CreateFolder(root.ID, "ch2")
	st.CreateFolder(root.ID, "a-first-by-name")
	names := names(t, st, root.ID)
	if strings.Join(names, ",") != "ch1,ch2,a-first-by-name" {
		t.Fatalf("order = %v", names)
	}
}

func TestPromptsAndRevisions(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "x")
	text := "A lighthouse.\n\n## Style\n- photo "
	p, v, err := newPrompt(st, f.ID, text)
	if err != nil || v.Number != 1 || v.Text != text {
		t.Fatalf("create: %v %v %v", p, v, err)
	}
	// One trailing space less is another text: formatting counts.
	if got, err := st.Revision(v.ID); err != nil || got.Text != text {
		t.Fatalf("whitespace must stay: %q %v", got.Text, err)
	}
	if _, _, err := newPrompt(st, f.ID, strings.TrimSpace(text)); err != nil {
		t.Fatal(err)
	}
	v2, err := st.AddRevision(p.Part, "A lighthouse at dusk.", "edit", "")
	if err != nil || v2.Number != 2 {
		t.Fatalf("AddRevision: %v %v", v2, err)
	}
	latest, err := st.LatestRevision(p.Part)
	if err != nil || latest.ID != v2.ID {
		t.Fatalf("LatestRevision: %v %v", latest, err)
	}
	list, err := st.Prompts(f.ID)
	if err != nil || len(list) != 2 || list[0].ID != p.ID || list[0].Latest.Number != 2 {
		t.Fatalf("Prompts: %+v %v", list, err)
	}
}

func TestInheritedPreset(t *testing.T) {
	st := openTest(t)
	a, _ := st.CreateFolder(0, "a")
	b, _ := st.CreateFolder(a.ID, "b")
	f, _ := st.CreateFolder(b.ID, "c")
	p, _, _ := newPrompt(st, f.ID, "t")
	got, err := st.InheritedPreset(p.ID)
	if err != nil || got != "" {
		t.Fatalf("none set: %q %v", got, err)
	}
	st.DB.Exec(`INSERT INTO folder_presets SELECT id, 'image', 'top' FROM folders WHERE name = 'a'`)
	if got, _ = st.InheritedPreset(p.ID); got != "top" {
		t.Fatalf("from grandparent: %q", got)
	}
	st.DB.Exec(`INSERT INTO folder_presets SELECT id, 'video', 'film' FROM folders WHERE name = 'b'`)
	if got, _ = st.InheritedPreset(p.ID); got != "top" {
		t.Fatalf("the preset for videos is not for images: %q", got)
	}
	st.DB.Exec(`INSERT INTO folder_presets SELECT id, 'image', 'mid' FROM folders WHERE name = 'b'`)
	if got, _ = st.InheritedPreset(p.ID); got != "mid" {
		t.Fatalf("nearest wins: %q", got)
	}
	st.DB.Exec(`UPDATE prompts SET preset_name = 'own' WHERE id = ?`, p.ID)
	if got, _ = st.InheritedPreset(p.ID); got != "own" {
		t.Fatalf("prompt's own: %q", got)
	}
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var uuidV7 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestAddImage(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "x")
	p, v, _ := newPrompt(st, f.ID, "a red apple")
	data := testPNG(t, 640, 320)
	img := &Image{
		PromptID: p.ID, RevisionID: v.ID, PresetName: "default", Endpoint: "http://e",
		Model: "m", Prompt: v.Text, Size: "640x320", Seed: 7,
		Request: []byte(`{"model":"m","prompt":"a red apple","size":"640x320","seed":7}`),
	}
	if err := st.AddImage(img, data); err != nil {
		t.Fatal(err)
	}
	if !uuidV7.MatchString(img.UUID) {
		t.Fatalf("uuid %q is not a v7", img.UUID)
	}
	if !regexp.MustCompile(`^prompts/` + itoa(p.ID) + `/` + img.UUID + `\.png$`).MatchString(img.File) {
		t.Fatalf("file %q", img.File)
	}
	abs := filepath.Join(st.Dir, filepath.FromSlash(img.File))
	got, err := os.ReadFile(abs)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("png not stored as given: %v", err)
	}
	th, err := os.ReadFile(ThumbFile(abs))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(th))
	if err != nil || cfg.Width != 256 || cfg.Height != 128 {
		t.Fatalf("thumb %dx%d %v", cfg.Width, cfg.Height, err)
	}
	var req, loras, origin string
	if err := st.DB.QueryRow(`SELECT request, loras, origin FROM drips WHERE uuid = ?`, img.UUID).
		Scan(&req, &loras, &origin); err != nil {
		t.Fatal(err)
	}
	if req != string(img.Request) || loras != "[]" || origin != "generate" {
		t.Fatalf("stored %q %q %q", req, loras, origin)
	}

	// A failed insert leaves no files behind.
	bad := &Image{PromptID: 9999, RevisionID: v.ID, Request: []byte(`{}`)}
	if err := st.AddImage(bad, data); err == nil {
		t.Fatal("insert with a missing prompt succeeded")
	}
	entries, _ := os.ReadDir(filepath.Dir(abs))
	if len(entries) != 2 {
		t.Fatalf("leftover files: %d entries", len(entries))
	}
	if err := st.AddImage(&Image{PromptID: p.ID, RevisionID: v.ID, Request: []byte(`{}`)}, []byte("not a png")); err == nil {
		t.Fatal("accepted a non-PNG")
	}
}

func TestSearchIndex(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "Majáky")
	_ = f
	f, _ = st.CreateFolder(0, "x")
	p, v, _ := newPrompt(st, f.ID, "Žena v pláštěnce u majáku")
	st.AddImage(&Image{PromptID: p.ID, RevisionID: v.ID, Prompt: "rendered lighthouse keeper", Request: []byte(`{}`)}, testPNG(t, 8, 8))
	for q, want := range map[string]string{"zena": "revision", "lighthouse": "drip"} {
		var kind string
		var ref sql.NullInt64
		if err := st.DB.QueryRow(`SELECT kind, ref_id FROM search WHERE search MATCH ?`, q).Scan(&kind, &ref); err != nil || kind != want {
			t.Errorf("search %q: %q %v", q, kind, err)
		}
	}
}

// newPrompt makes a prompt with text as its rev1.
func newPrompt(st *Store, folderID int64, text string) (Prompt, Revision, error) {
	p, err := st.CreateEmptyPrompt(folderID)
	if err != nil {
		return p, Revision{}, err
	}
	v, err := st.AddRevision(p.Part, text, "edit", "")
	return p, v, err
}

// All of a prompt is in one folder, which goes with it, and its number is never given again.
func TestPromptFolder(t *testing.T) {
	st := openTest(t)
	f, _ := st.CreateFolder(0, "f")
	add := func() (Prompt, string) {
		p, v, _ := newPrompt(st, f.ID, "t")
		for range 2 {
			if err := st.AddImage(&Image{PromptID: p.ID, RevisionID: v.ID, Size: "8x8", Request: []byte("{}")}, testPNG(t, 8, 8)); err != nil {
				t.Fatal(err)
			}
		}
		dir := filepath.Join(st.Dir, "prompts", itoa(p.ID))
		if e, _ := os.ReadDir(dir); len(e) != 4 {
			t.Fatalf("%d files in %s", len(e), dir)
		}
		return p, dir
	}
	p, dir := add()
	if err := st.DeletePrompt(p.ID); err != nil {
		t.Fatal(err)
	}
	q, dir2 := add()
	if q.ID == p.ID {
		t.Error("the number of a deleted prompt came again")
	}
	if err := st.DeleteFolder(f.ID); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dir, dir2} {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", d, err)
		}
	}
}
