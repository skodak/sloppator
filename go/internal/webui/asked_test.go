package webui

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/store"
)

// What was asked is kept with its answer and what became of it, and can become one of
// the user's own requests.
func TestAsked(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "A cat.")
	pid := itoa(p.ID)
	q := "?folder=" + itoa(f.ID) + "&prompt=" + pid
	must(t, c.get("/?settings=requests"), 200, "Nothing yet.")
	fake.answer = "A <cat> at night."
	ask := func() {
		t.Helper()
		must(t, c.act("/parts/"+partOf(pid)+"/ai/ask"+q, url.Values{"text": {"A cat."}, "request": {"at <night>"}}), 200)
		if drain(s) == 0 { // an image may be in the queue too
			t.Fatal("not run")
		}
	}
	outcome := func(want string) store.Ask {
		t.Helper()
		l, err := st.AskedList(9)
		if err != nil || len(l) != 1 {
			t.Fatalf("%+v %v", l, err)
		}
		u, err := st.AskUses(l[0].ID, 9)
		if err != nil || u[0].Outcome != want {
			t.Fatalf("want %s: %+v %v", want, u, err)
		}
		return u[0]
	}
	ask()
	if a := outcome(store.AskWaiting); a.Answer != fake.answer || a.BaseText != "A cat." || a.Model != "chat-model" || a.Asked == "" {
		t.Errorf("%+v", a)
	}
	must(t, c.act("/parts/"+partOf(pid)+"/ai/retry"+q, nil), 200)
	outcome(store.AskRetried)
	drain(s)
	must(t, c.act("/parts/"+partOf(pid)+"/ai/discard"+q, nil), 200)
	outcome(store.AskDiscarded)
	must(t, c.act("/parts/"+partOf(pid)+"/ai/restore", nil), 204)
	outcome(store.AskWaiting)
	must(t, c.act("/parts/"+partOf(pid)+"/generate"+q, url.Values{"text": {"A cat."}, "dropai": {"1"}}), 200)
	outcome(store.AskOwn)
	ask()
	must(t, c.act("/parts/"+partOf(pid)+"/ai/accept"+q, url.Values{"text": {"A cat."}}), 200)
	id := itoa(outcome(store.AskAccepted).ID)

	must(t, c.get("/?settings=requests"), 200, "at &lt;night&gt;", "asked 3×, accepted 1×", `hx-get="/asked/`+id+`"`)
	must(t, c.get("/asked/"+id), 200, "accepted as rev2", "generated my own text", "asked again", "<ins", "&lt;", "chat-model")

	// Saved after what stands in the form, under its type.
	must(t, c.act("/asked/"+id+"/save?settings=requests", url.Values{"text": {"# Prompts\n\n## Day\nMake it day.\n\n# Edits\n\n## Hat\nAdd a hat."}}), 200, `id="setreq"`, "Make it day.")
	own, err := ai.OwnRequests(s.instrDir)
	if err != nil || own != "# Prompts\n\n## Day\nMake it day.\n\n## at <night>\nat <night>\n\n# Edits\n\n## Hat\nAdd a hat.\n" {
		t.Errorf("%q %v", own, err)
	}
	must(t, c.act("/asked/"+id+"/save?settings=requests", url.Values{"text": {own}}), 400, "among your requests already")

	// Suggested while typing: only what was asked, not the ready-made requests.
	must(t, c.get("/parts/"+partOf(pid)+"/ai/suggest?q=AT"), 200, `data-fillask="at &lt;night&gt;"`)
	must(t, c.get("/parts/"+partOf(pid)+"/ai/suggest"), 200, `data-fillask="at &lt;night&gt;"`)
	for _, none := range []string{"zebra", "make", "fix+typ", "ight", "at+%3Cnight%3E"} { // the last is there already
		if b := must(t, c.get("/parts/"+partOf(pid)+"/ai/suggest?q="+none), 200); strings.Contains(b, "button") {
			t.Errorf("%s: %s", none, b)
		}
	}

	must(t, c.get("/dlg/asked/"+id+"/delete"), 200, "All 3 times")
	must(t, c.act("/asked/"+id+"/delete", nil), 200)
	must(t, c.get("/asked/"+id), 404)

	ask()
	must(t, c.get("/dlg/history/purge"), 200, "1 question to the AI")
	must(t, c.act("/settings/purge-history", nil), 204)
	if n, _ := st.CountAsks(); n != 0 {
		t.Errorf("%d after the purge", n)
	}
	// The answer still waits with its prompt, and can be accepted.
	must(t, c.act("/parts/"+partOf(pid)+"/ai/accept"+q, url.Values{"text": {"A cat."}}), 200)
	if b, _ := os.ReadFile(s.instrDir + "/requests.md"); !strings.Contains(string(b), "at <night>") {
		t.Error("the purge took the own requests")
	}
}
