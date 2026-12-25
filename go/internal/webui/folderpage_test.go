package webui

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

// All of a folder as a page of tiles; the folders beside it lead to the same view, and a click on an item goes inside it.
func TestFolderPage(t *testing.T) {
	_, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "Possums")
	g, _ := st.CreateFolder(0, "Deer")
	p, _ := st.CreatePromptFor(f.ID, store.MediaImage)
	if _, err := st.CreateCollection(f.ID, ""); err != nil {
		t.Fatal(err)
	}
	fid, gid, pid := itoa(f.ID), itoa(g.ID), itoa(p.ID)
	if body := must(t, c.get("/?folder="+fid), 200, `<a class="fall" href="/?folder=`+fid+`&amp;all"`, `class="n" href="/?folder=`+gid+`&amp;all"`, `id="prompts"`); strings.Contains(body, `id="folderpage"`) {
		t.Error("not asked for")
	}
	body := must(t, c.get("/?folder="+fid+"&all"), 200, `id="folderpage"`, "2 items", `<h1 class="fname"><a class="fall" href="/?folder=`+fid+`"`, `class="n" href="/?folder=`+gid+`&amp;all"`, `href="/?folder=`+fid+`&amp;prompt=`+pid+`"`, `data-kind="collection"`)
	for _, no := range []string{`id="prompts"`, `id="strip"`, `id="stage"`, `class="mid"`} {
		if strings.Contains(body, no) {
			t.Errorf("it has %s", no)
		}
	}
	must(t, c.get("/col/folderpage?folder="+fid+"&all"), 200, "2 items")
	must(t, c.act("/prompts/"+pid+"/move", url.Values{"folder": {gid}, "index": {"0"}}), 204)
	must(t, c.get("/col/folderpage?folder="+fid+"&all"), 200, "1 item<")
	must(t, c.get("/?folder="+gid+"&all&prompt="+pid), 200, `id="prompts"`) // an item wins
	must(t, c.get("/?folder=999&all"), 200, "Select a folder")
}

// Many items at once: moved in the order they stand in, deleted with all in them; what is not in the folder stays.
func TestFolderPageItems(t *testing.T) {
	_, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "Possums")
	g, _ := st.CreateFolder(0, "Deer & co")
	a, _ := st.CreatePromptFor(f.ID, store.MediaImage)
	coll, _ := st.CreateCollection(f.ID, "Night")
	arc, _ := st.CreateArchive(f.ID, "Kept")
	b, _ := st.CreatePromptFor(f.ID, store.MediaVideo)
	other, _ := st.CreatePromptFor(g.ID, store.MediaImage)
	q := "?from=" + itoa(f.ID) + "&prompts=" + itoa(b.ID) + "&prompts=" + itoa(a.ID) + "&prompts=" + itoa(other.ID) + "&archives=" + itoa(arc.ID)
	must(t, c.get("/items/move"+q), 200, "Move 3 items", "Deer &amp; co", "here now")
	rec := c.act("/items/move"+q, url.Values{"folder": {itoa(g.ID)}, "open": {"1"}})
	if must(t, rec, 204); !strings.Contains(rec.Header().Get("HX-Trigger"), "Moved 3 items to Deer") {
		t.Error(rec.Header())
	}
	body := must(t, c.get("/col/folderpage?folder="+itoa(g.ID)+"&all"), 200, "4 items")
	at := -1
	for _, x := range []string{`data-kind="prompt" data-id="` + itoa(other.ID), `data-kind="prompt" data-id="` + itoa(a.ID), `data-kind="archive"`, `data-kind="prompt" data-id="` + itoa(b.ID)} {
		if i := strings.Index(body, x); i <= at {
			t.Errorf("%s at %d after %d", x, i, at)
		} else {
			at = i
		}
	}
	must(t, c.get("/items/move"+q), 400, "any more")
	for _, from := range []string{"", "?from=0", "?from=999"} {
		must(t, c.act("/items/delete"+from, url.Values{"collections": {itoa(coll.ID)}, "prompts": {itoa(a.ID)}}), 404)
	}
	must(t, c.act("/items/move?from="+itoa(g.ID)+"&prompts="+itoa(a.ID), url.Values{"folder": {"999"}}), 404)

	q = "?from=" + itoa(g.ID) + "&prompts=" + itoa(b.ID) + "&archives=" + itoa(arc.ID) + "&collections=" + itoa(coll.ID)
	must(t, c.get("/dlg/items/delete"+q), 200, "Delete 2 items?", "1 prompt with no images", "1 archive with 0 items")
	must(t, c.act("/items/delete"+q, nil), 204)
	must(t, c.get("/col/folderpage?folder="+itoa(g.ID)+"&all"), 200, "2 items")
	must(t, c.get("/col/folderpage?folder="+itoa(f.ID)+"&all"), 200, "1 item<", "Night")
}

// The page of all folders has the one tree of the page, with the items of each folder.
func TestTreePage(t *testing.T) {
	_, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "Possums")
	g, _ := st.CreateFolder(f.ID, "Night")
	p, _ := st.CreatePromptFor(g.ID, store.MediaImage)
	body := must(t, c.get("/?folder="+itoa(f.ID)+"&tree"), 200, `id="treepage"`, `href="/?folder=`+itoa(g.ID)+`&amp;all"`, "0 items", "1 item<",
		`href="/?folder=`+itoa(g.ID)+`&amp;prompt=`+itoa(p.ID)+`"`)
	if strings.Count(body, `id="folders"`) != 1 || strings.Contains(body, `id="prompts"`) || strings.Contains(body, `id="strip"`) {
		t.Error("not one tree alone")
	}
	must(t, c.get("/?tree"), 200, `id="treepage"`)
	must(t, c.get("/col/folders?tree="), 200, `class="shelf"`)
	if body := must(t, c.get("/?folder="+itoa(f.ID)), 200, `id="folders"`, `href="/?folder=`+itoa(f.ID)+`&amp;tree"`); strings.Contains(body, `class="shelf"`) {
		t.Error("the column has the items")
	}
}

// A folder added on the page of all folders does not lead away from it.
func TestTreeAddFolder(t *testing.T) {
	_, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "Possums")
	must(t, c.get("/?tree"), 200, `id="newfolder"`, `data-addfolder="`+itoa(f.ID)+`"`)
	if body := must(t, c.get("/?folder="+itoa(f.ID)), 200, "Manage folders"); strings.Contains(body, "newfolder") || strings.Contains(body, "data-addfolder") {
		t.Error("folders are added only there")
	}
	rec := c.act("/folders", url.Values{"parent": {itoa(f.ID)}, "name": {"Night"}})
	if must(t, rec, 204); rec.Header().Get("HX-Redirect") != "" || !strings.Contains(rec.Header().Get("HX-Trigger"), `"mig:newfolder"`) {
		t.Error(rec.Header())
	}
}

// Nor does a folder deleted there, also the one of the URL.
func TestTreeDeleteFolder(t *testing.T) {
	_, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "Possums")
	st.CreateFolder(0, "Night")
	req := httptest.NewRequest("POST", "/folders/"+itoa(f.ID)+"/delete", nil)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("X-CSRF-Token", c.cookies[csrfCookie])
	req.Header.Set("Origin", "https://"+c.host)
	req.Header.Set("HX-Current-URL", "https://"+c.host+"/?folder="+itoa(f.ID)+"&tree")
	rec := c.do(req)
	if must(t, rec, 204); rec.Header().Get("HX-Redirect") != "" || !strings.Contains(rec.Header().Get("HX-Trigger"), "mig:dlgclose") {
		t.Error(rec.Header())
	}
	if body := must(t, c.get("/col/folders?folder="+itoa(f.ID)+"&tree"), 200, "Night"); strings.Contains(body, "Possums") {
		t.Error("still there")
	}
}
