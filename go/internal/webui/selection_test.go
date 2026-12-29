package webui

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

func TestSelectionPages(t *testing.T) {
	_, st, c, _ := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _ := st.CreateEmptyPrompt(f.ID)
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	c.sendFile("/parts/"+partOf(pid)+"/sources", "hat.png", sized(t, 64, 64))
	c.sendFile("/parts/"+partOf(pid)+"/sources", "possum.png", sized(t, 64, 64))
	all, _ := st.Sources(p.Part)
	hat, possum := itoa(all[0].ID), itoa(all[1].ID)
	must(t, c.act("/parts/"+partOf(pid)+"/save"+q, url.Values{"text": {"swap"}}), 200, "rev1 saved")
	v1, _ := st.LatestRevision(p.Part)

	// A mark is a change: the status line comes with the tiles.
	must(t, c.act("/sources/"+hat+"/use", url.Values{"use": {"picture"}, "on": {"0"}}), 204)
	must(t, c.get("/col/sources"+q), 200, `id="edstatus" hx-swap-oob="true" class="edstatus dirty"`)
	must(t, c.act("/parts/"+partOf(pid)+"/changes"+q, url.Values{"text": {"swap"}}), 200, "hat.png", "no longer used", "Same text.", "Revert changes")
	rec := c.act("/parts/"+partOf(pid)+"/discard"+q, url.Values{})
	must(t, rec, 200, "rev1 saved")
	var ev map[string]map[string]string
	if err := json.Unmarshal([]byte(rec.Header().Get("HX-Trigger")), &ev); err != nil || ev["mig:draftgone"]["undo"] == "" || ev["mig:settext"]["text"] != "swap" {
		t.Fatal(rec.Header(), err)
	}
	undo := "/draft-undo/" + ev["mig:draftgone"]["undo"]
	must(t, c.act(undo, url.Values{}), 200, `"part":"`+partOf(pid)+`"`, `"text":"swap"`)
	must(t, c.act(undo, url.Values{}), 410)
	must(t, c.get("/col/sources"+q), 200, "edstatus dirty")

	// Generate saves it as a revision; the first one can still be made as it was, until a source is gone.
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"swap"}}), 200, "rev2 saved")
	must(t, c.get("/col/strip"+q), 200, "other sources")
	old := func() int {
		return c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"swap"}, "revision": {itoa(v1.ID)}}).Code
	}
	if code := old(); code != 200 {
		t.Fatal(code)
	}
	jobs, _ := st.QueuedJobs()
	if len(jobs) != 2 || !strings.Contains(string(jobs[1].Params), `"picture_source_ids":[`+hat+`,`+possum+`]`) || strings.Contains(string(jobs[0].Params), "picture_source_ids") {
		t.Errorf("%+v", jobs)
	}
	page := "/col/diff" + q + "&diff=" + itoa(v1.ID)
	body := must(t, c.get(page), 200, "<b>Source media</b>", "hat.png", "&lt;Picture 2&gt;", "Changed", "Restore revision")
	if strings.Contains(body, "gone") {
		t.Error(body)
	}
	must(t, c.act("/revisions/"+itoa(v1.ID)+"/restore"+q+"&diff="+itoa(v1.ID), url.Values{}), 200, `id="diff"`)
	if all, _ = st.Sources(p.Part); len(all.Pictures()) != 2 {
		t.Errorf("%+v", all)
	}
	must(t, c.act("/sources/"+hat+"/delete", url.Values{}), 200)
	if code := old(); code != 409 {
		t.Error(code)
	}
	must(t, c.get(page), 200, "<em>gone</em>", "Restore revision")
	rec = c.act("/revisions/"+itoa(v1.ID)+"/restore"+q, url.Values{})
	if h := rec.Header().Get("HX-Trigger"); !strings.Contains(h, "One of its sources is gone.") {
		t.Error(h)
	}

	// A copy of a result can be made again.
	img := store.Image{PromptID: p.ID, RevisionID: v1.ID, Origin: "generate", Size: "64x64", Request: []byte("{}")}
	if err := st.AddImage(&img, sized(t, 64, 64)); err != nil {
		t.Fatal(err)
	}
	x, _ := st.SourceFromImage(p.Part, img.ID, 0)
	v3, _, _ := st.SaveText(p.Part, "again", "edit", "")
	_ = st.SetUse(x.Part, x.ID, store.Use{})
	_, _, _ = st.SaveText(p.Part, "last", "edit", "")
	must(t, c.act("/sources/"+itoa(x.ID)+"/delete", url.Values{}), 200)
	must(t, c.get("/col/diff"+q+"&diff="+itoa(v3.ID)), 200, "Restore, same places", "Restore, same files", "/img/"+img.UUID+".thumb")
	must(t, c.act("/revisions/"+itoa(v3.ID)+"/restore"+q, url.Values{"files": {"1"}}), 200)
	if all, _ = st.Sources(p.Part); len(all) != 2 || !all[1].Used() || all[1].Slot != x.ID {
		t.Errorf("%+v", all)
	}
	must(t, c.get("/revisions/"+itoa(v3.ID)+"/like"), 200, "possum.png")
}
