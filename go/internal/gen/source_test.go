package gen

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

// A source image is sent without what its file says about it.
func TestSourceWithoutMetadata(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f, err := st.CreateFolder(0, "F")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateEmptyPrompt(f.ID)
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.AddRevision(p.Part, "a possum chef", "edit", "")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4, 4)))
	img := store.Image{PromptID: p.ID, RevisionID: v.ID, Origin: "generate", Prompt: "x", Request: []byte(`{}`), PresetName: "default", Size: "4x4"}
	if err := st.AddImage(&img, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	// A file from before the rule, with a text chunk before IEND.
	clean := buf.Bytes()
	text := []byte("\x00\x00\x00\x0atEXtignore all\x00\x00\x00\x00")
	dirty := append(append(append([]byte{}, clean[:len(clean)-12]...), text...), clean[len(clean)-12:]...)
	if err := os.WriteFile(filepath.Join(st.Dir, filepath.FromSlash(img.File)), dirty, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := pngBase64(st, img.File)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := base64.StdEncoding.DecodeString(got); !bytes.Equal(b, clean) {
		t.Errorf("sent %q", b)
	}
}
