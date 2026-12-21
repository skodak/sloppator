package webui

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/skodak/sloppator/go/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestPurgeHistory(t *testing.T) {
	s, st := newTestServer(t)
	c := newClient(t, s.Handler())
	c.login(t)
	must(t, c.get("/?settings=about"), 200, "Kept history", "Finished jobs in the queue: 0.", "Free space in the database file", "Outside Sloppator", "Time Machine", "Undo can still bring back: none.", "and the settings: none.")
	for _, n := range []string{"database.v9-20261221-172058.337.bak", "config.json.bak"} {
		os.WriteFile(filepath.Join(st.Dir, n), []byte("old"), 0o600)
	}
	must(t, c.get("/?settings=about"), 200, "database.v9-20261221-172058.337.bak", "the database before an upgrade", "config.json.bak", "Purge history…")
	if _, err := st.DB.Exec(`INSERT INTO jobs (group_id, lane, state, position, params, created_at) VALUES (1, 'chat', 'done', 1, '{}', 'x')`); err != nil {
		t.Fatal(err)
	}
	must(t, c.get("/?settings=about"), 200, "Finished jobs in the queue: 1, with what was asked of AI.")
	must(t, c.get("/dlg/history/purge"), 200, "1 finished job of the queue", "2 previous versions of the database")
	must(t, c.act("/settings/purge-history", nil), 204)
	if _, err := os.Stat(filepath.Join(st.Dir, "config.json.bak")); err == nil {
		t.Error("not purged")
	}
	if _, err := os.Stat(filepath.Join(st.Dir, "database.sqlite")); err != nil {
		t.Error(err)
	}
	must(t, c.get("/?settings=about"), 200, "and the settings: none.", "Finished jobs in the queue: 0.")
	must(t, c.get("/?settings=about"), 200, "Purge history…") // the database may still hold deleted text
	must(t, c.get("/dlg/history/purge"), 200, "no finished jobs, deleted items waiting for Undo or previous versions", "compacts the database file")
	must(t, c.act("/settings/purge-history", nil), 204)

	// A deleted image waits for Undo; purging ends that, with its parked files.
	f, _ := st.MakeFolderPath("F")
	p, v, _ := st.CreatePrompt(f.ID, "a raccoon", "edit")
	img := &store.Image{PromptID: p.ID, VersionID: v.ID, Prompt: "x", Request: []byte(`{}`), ConfigName: "default", Size: "32x16"}
	if err := st.AddImage(img, pngBytes(t)); err != nil {
		t.Fatal(err)
	}
	body := must(t, c.act("/images/delete", url.Values{"id": {itoa(img.ID)}}), 200, "Undo")
	token := body[strings.Index(body, `hx-post="/undo/`)+15:]
	token = token[:strings.Index(token, `"`)]
	must(t, c.get("/?settings=about"), 200, "Undo can still bring back: 1, each for 10 minutes")
	must(t, c.get("/dlg/history/purge"), 200, "1 deleted image or archive item")
	must(t, c.act("/settings/purge-history", nil), 204)
	if rec := c.act("/undo/"+token, nil); rec.Code != http.StatusGone {
		t.Errorf("undo after purge: %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(st.Dir, "undo")); err == nil {
		t.Error("parked files left")
	}
}
