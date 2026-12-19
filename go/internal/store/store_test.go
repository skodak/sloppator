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
	f, err := st.MakeFolderPath("Rooftop/ch1/p3")
	if err != nil {
		t.Fatal(err)
	}
	// Idempotent and case-insensitive.
	f2, err := st.MakeFolderPath("/rooftop/CH1/p3/")
	if err != nil {
		t.Fatal(err)
	}
	if f2.ID != f.ID {
		t.Fatalf("mkdir -p made a second folder: %d vs %d", f2.ID, f.ID)
	}
	got, err := st.FolderByPath("ROOFTOP/ch1/P3")
	if err != nil || got.ID != f.ID {
		t.Fatalf("FolderByPath: %v %v", got, err)
	}
	path, err := st.FolderPath(f.ID)
	if err != nil || path != "Rooftop/ch1/p3" {
		t.Fatalf("FolderPath = %q %v", path, err)
	}
	if _, err := st.FolderByPath("Rooftop/nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	for _, bad := range []string{"", "/", "a//b", "bad name", "-x", "a/b c", strings.Repeat("x", 65)} {
		if _, err := st.MakeFolderPath(bad); err == nil {
			t.Errorf("MakeFolderPath(%q) accepted", bad)
		}
	}
	// Siblings keep creation order.
	st.MakeFolderPath("Rooftop/ch2")
	st.MakeFolderPath("Rooftop/a-first-by-name")
	root, _ := st.FolderByPath("Rooftop")
	kids, err := st.ChildFolders(root.ID)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, k := range kids {
		names = append(names, k.Name)
	}
	if strings.Join(names, ",") != "ch1,ch2,a-first-by-name" {
		t.Fatalf("order = %v", names)
	}
}

func TestPromptsAndVersions(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("x")
	text := "A lighthouse.\n\n## Style\n- photo "
	p, v, created, err := st.FindOrCreatePrompt(f.ID, text, "cli")
	if err != nil || !created || v.Number != 1 || v.Text != text {
		t.Fatalf("create: %v %v %v %v", p, v, created, err)
	}
	// Same text, byte for byte: same prompt.
	p2, _, created, err := st.FindOrCreatePrompt(f.ID, text, "cli")
	if err != nil || created || p2.ID != p.ID {
		t.Fatalf("find: %v %v %v", p2, created, err)
	}
	// One trailing space less is a different prompt: formatting counts.
	p3, _, created, err := st.FindOrCreatePrompt(f.ID, strings.TrimSpace(text), "cli")
	if err != nil || !created || p3.ID == p.ID {
		t.Fatalf("whitespace must matter: %v %v %v", p3, created, err)
	}
	v2, err := st.AddVersion(p.ID, "A lighthouse at dusk.", "edit", "")
	if err != nil || v2.Number != 2 {
		t.Fatalf("AddVersion: %v %v", v2, err)
	}
	latest, err := st.LatestVersion(p.ID)
	if err != nil || latest.ID != v2.ID {
		t.Fatalf("LatestVersion: %v %v", latest, err)
	}
	// The old text no longer matches: only the current version counts.
	_, _, created, _ = st.FindOrCreatePrompt(f.ID, text, "cli")
	if !created {
		t.Fatal("matched a superseded version")
	}
	list, err := st.Prompts(f.ID)
	if err != nil || len(list) != 3 || list[0].ID != p.ID || list[0].Latest.Number != 2 {
		t.Fatalf("Prompts: %+v %v", list, err)
	}
}

func TestInheritedConfig(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("a/b/c")
	p, _, _ := st.CreatePrompt(f.ID, "t", "edit")
	got, err := st.InheritedConfig(p.ID)
	if err != nil || got != "" {
		t.Fatalf("none set: %q %v", got, err)
	}
	st.DB.Exec(`UPDATE folders SET config_name = 'top' WHERE name = 'a'`)
	if got, _ = st.InheritedConfig(p.ID); got != "top" {
		t.Fatalf("from grandparent: %q", got)
	}
	st.DB.Exec(`UPDATE folders SET config_name = 'mid' WHERE name = 'b'`)
	if got, _ = st.InheritedConfig(p.ID); got != "mid" {
		t.Fatalf("nearest wins: %q", got)
	}
	st.DB.Exec(`UPDATE prompts SET config_name = 'own' WHERE id = ?`, p.ID)
	if got, _ = st.InheritedConfig(p.ID); got != "own" {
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
	f, _ := st.MakeFolderPath("x")
	p, v, _ := st.CreatePrompt(f.ID, "a red apple", "cli")
	data := testPNG(t, 640, 320)
	img := &Image{
		PromptID: p.ID, VersionID: v.ID, ConfigName: "default", Endpoint: "http://e",
		Model: "m", Prompt: v.Text, Size: "640x320", Seed: 7,
		Request: []byte(`{"model":"m","prompt":"a red apple","size":"640x320","seed":7}`),
	}
	if err := st.AddImage(img, data); err != nil {
		t.Fatal(err)
	}
	if !uuidV7.MatchString(img.UUID) {
		t.Fatalf("uuid %q is not a v7", img.UUID)
	}
	if !regexp.MustCompile(`^images/\d{8}/` + img.UUID + `\.png$`).MatchString(img.File) {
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
	if err := st.DB.QueryRow(`SELECT request, loras, origin FROM images WHERE uuid = ?`, img.UUID).
		Scan(&req, &loras, &origin); err != nil {
		t.Fatal(err)
	}
	if req != string(img.Request) || loras != "[]" || origin != "generate" {
		t.Fatalf("stored %q %q %q", req, loras, origin)
	}

	// A failed insert leaves no files behind.
	bad := &Image{PromptID: 9999, VersionID: v.ID, Request: []byte(`{}`)}
	if err := st.AddImage(bad, data); err == nil {
		t.Fatal("insert with a missing prompt succeeded")
	}
	entries, _ := os.ReadDir(filepath.Dir(abs))
	if len(entries) != 2 {
		t.Fatalf("leftover files: %d entries", len(entries))
	}
	if err := st.AddImage(&Image{PromptID: p.ID, VersionID: v.ID, Request: []byte(`{}`)}, []byte("not a png")); err == nil {
		t.Fatal("accepted a non-PNG")
	}
}

func TestSearchIndex(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("Majáky")
	_ = f
	f, _ = st.MakeFolderPath("x")
	p, v, _ := st.CreatePrompt(f.ID, "Žena v pláštěnce u majáku", "edit")
	st.AddImage(&Image{PromptID: p.ID, VersionID: v.ID, Prompt: "rendered lighthouse keeper", Request: []byte(`{}`)}, testPNG(t, 8, 8))
	for q, want := range map[string]string{"zena": "version", "lighthouse": "image"} {
		var kind string
		var ref sql.NullInt64
		if err := st.DB.QueryRow(`SELECT kind, ref_id FROM search WHERE search MATCH ?`, q).Scan(&kind, &ref); err != nil || kind != want {
			t.Errorf("search %q: %q %v", q, kind, err)
		}
	}
}
