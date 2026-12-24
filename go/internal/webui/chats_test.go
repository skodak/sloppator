package webui

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/store"
)

func TestChats(t *testing.T) {
	s, st, c, fake := aiServer(t)
	must(t, c.get("/?chats"), 200, `class="chatmodel"`, ">chat-model</span>", `id="chatpage"`, "</svg> New chat</a>", `id="chatin-0"`, `hx-post="/chats"`, ">Help</a>")
	must(t, c.act("/chats", url.Values{"text": {"  \r\n"}}), 400, "Type a question first.")

	// A new chat: the question at once, its title the first line, the answer queued.
	rec := c.act("/chats", url.Values{"text": {"How do possums wash food?\r\nBriefly."}})
	must(t, rec, 204)
	list, _ := st.Chats()
	if len(list) != 1 || list[0].Title != "How do possums wash food?" || !strings.Contains(rec.Header().Get("HX-Redirect"), "chat="+itoa(list[0].ID)) {
		t.Fatalf("%+v %v", list, rec.Header())
	}
	id := itoa(list[0].ID)
	q := "?chat=" + id
	j, _ := st.LastChatJob(list[0].ID)
	if j.PromptID.Valid || string(j.Params) != `{"task":"chat","chat_id":`+id+`}` {
		t.Errorf("job %+v %s", j, j.Params)
	}
	body := must(t, c.get("/"+q), 200, "How do possums wash food?\nBriefly.", `id="chatwait" class="cmsg assistant cwait"`, "data-busy", `data-stopjob="`+itoa(j.ID)+`"`, `id="chatin-`+id+`"`)
	if strings.Contains(body, `class="strip`) {
		t.Error("the history strip on the chat page")
	}
	must(t, c.get("/?queue"), 200, "How do possums wash food?")
	must(t, c.act("/chats/"+id+"/send", url.Values{"text": {"More?"}}), 409, "Wait for the answer first.")

	// The answer as it is written, then whole, as Markdown.
	fake.answer = "They **dunk** it. <b>no</b>"
	fake.during = func() {
		must(t, c.get("/col/chatwait"+q), 200, `id="chatwait"`, "They <strong>dunk</strong>", "data-stopjob")
	}
	drain(s)
	fake.during = nil
	must(t, c.get("/col/chatwait"+q), 204)
	body = must(t, c.get("/col/chatlog"+q), 200, "They <strong>dunk</strong> it. &lt;b&gt;no&lt;/b&gt;", "data-copytext", "<div class=\"ctext copytext\">How do possums wash food?\nBriefly.</div>")
	if strings.Contains(body, "data-busy") || strings.Contains(body, "cwait") {
		t.Error("still waiting")
	}
	sys := fake.chats[len(fake.chats)-1].Messages
	if len(sys) != 2 || sys[0].Role != "system" || !strings.Contains(sys[0].Content.(string), "Sloppator") || sys[1].Content != "How do possums wash food?\nBriefly." {
		t.Errorf("sent %+v", sys)
	}

	// The next question, with the whole conversation; a failure, Try again.
	must(t, c.act("/chats/"+id+"/send", url.Values{"text": {"And cats?"}}), 200, "And cats?", "cwait")
	fake.fail = errors.New("no memory")
	drain(s)
	must(t, c.get("/col/chatlog"+q), 200, "No answer: no memory", "/chats/"+id+"/retry")
	if n := len(fake.chats[len(fake.chats)-1].Messages); n != 4 {
		t.Errorf("sent %d messages", n)
	}
	fake.fail = nil
	fake.answer = "They lick."
	must(t, c.act("/chats/"+id+"/retry", nil), 200, "cwait")
	drain(s)
	must(t, c.get("/col/chatlog"+q), 200, "They lick.")
	must(t, c.act("/chats/"+id+"/retry", nil), 409, "has its answer")
	if ms, _ := st.ChatMessages(list[0].ID); len(ms) != 4 || ms[3].Role != store.RoleAssistant {
		t.Errorf("%+v", ms)
	}

	// Rename, search, delete.
	must(t, c.act("/chats/"+id+"/rename", url.Values{"title": {"Washing"}}), 204)
	must(t, c.get("/col/chatlist?chats"), 200, "Washing", "4 messages")
	must(t, c.get("/?search=lick"), 200, "Chats", "Washing", q+"#m")
	must(t, c.get("/dlg/chat/"+id+"/delete"), 200, "Delete chat Washing?", "Its 4 messages")
	must(t, c.act("/chats/"+id+"/send", url.Values{"text": {"Last one"}}), 200)
	rec = c.act("/chats/"+id+"/delete", nil)
	must(t, rec, 204)
	if js, _ := st.QueuedJobs(); len(js) != 0 {
		t.Errorf("its job stays: %+v", js)
	}
	must(t, c.get("/"+q), 200, `id="chatin-0"`) // gone: a new one
	must(t, c.act("/chats/"+id+"/send", url.Values{"text": {"x"}}), 404)
}

// How the model talks is chosen for a new chat and stays; the next one begins with that of the last.
func TestChatPersonality(t *testing.T) {
	s, st, c, _ := aiServer(t)
	must(t, c.get("/?chats"), 200, `form="chatin-0"`, "<option selected>Good bloke</option>", "<option>Bro</option>", "<option>Support guy</option>")
	must(t, c.act("/chats", url.Values{"text": {"Hi"}, "personality": {"Support guy"}}), 204)
	list, _ := st.Chats()
	id := itoa(list[0].ID)
	if body := must(t, c.get("/?chat="+id), 200, "Personality: Support guy"); strings.Contains(body, `name="personality"`) {
		t.Error("it can be changed later")
	}
	must(t, c.get("/?chats"), 200, "<option selected>Support guy</option>")

	// The good bloke of "Let's discuss this" was not chosen by anybody.
	talk, _ := st.CreateChat("x", ai.DefaultPersonality)
	st.AddChatMessage(talk.ID, store.RoleAssistant, "What do you want to change then?")
	must(t, c.get("/?chats"), 200, "<option selected>Support guy</option>")

	// One whose file is gone.
	mine := filepath.Join(s.instrDir, "personalities", "Grumpy.md")
	os.MkdirAll(filepath.Dir(mine), 0o700)
	os.WriteFile(mine, []byte("BAH."), 0o600)
	must(t, c.act("/chats", url.Values{"text": {"Hi"}, "personality": {"Grumpy"}}), 204)
	must(t, c.get("/?chats"), 200, "<option selected>Grumpy</option>")
	os.Remove(mine)
	must(t, c.get("/?chats"), 200, "<option selected>Good bloke</option>")
}

// A code block of an answer becomes a prompt, its text exactly as it is.
func TestPromptFromChat(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "Possums")
	id := itoa(f.ID)
	must(t, c.act("/prompts", url.Values{"folder": {id}, "text": {" A possum,\r\n\r\n  at night \n"}}), 204)
	ps, err := st.Prompts(f.ID)
	if err != nil || len(ps) != 1 {
		t.Fatalf("%+v %v", ps, err)
	}
	if v, _ := st.LatestRevision(ps[0].ID); v.Text != " A possum,\n\n  at night \n" || v.Source != "ai" || v.Number != 1 {
		t.Errorf("%+v", v)
	}
	must(t, c.act("/prompts", url.Values{"folder": {id}, "text": {" \n"}}), 400, "no text")

	// The answer shows it under the block it came from.
	must(t, c.act("/chats", url.Values{"text": {"Two prompts"}}), 204)
	fake.answer = "One:\n```\nA possum\n```\nTwo:\n```\nA pub\n```\nCheers."
	drain(s)
	list, _ := st.Chats()
	ms, _ := st.ChatMessages(list[0].ID)
	chat, msg := itoa(list[0].ID), itoa(ms[1].ID)
	if body := must(t, c.get("/?chat="+chat), 200, "A pub"); strings.Contains(body, `class="made"`) {
		t.Error("nothing was made yet")
	}
	must(t, c.act("/prompts", url.Values{"folder": {id}, "text": {"A pub"}, "message": {msg}, "block": {"1"}}), 204)
	body := must(t, c.get("/?chat="+chat), 200, `id="made`+msg+`-1"`, "no image yet", "<small>Possums</small>")
	if i := strings.Index(body, `class="made"`); i < strings.Index(body, "Two:") || i > strings.Index(body, "Cheers.") {
		t.Error("under the wrong block")
	}
	ps, _ = st.Prompts(f.ID)
	made := "/col/chatmade?chat=" + chat + "&message=" + msg + "&block=1"
	must(t, c.get(made), 200, "prompt="+itoa(ps[1].ID))

	// Generate now: one image, and the chat stays.
	now := url.Values{"folder": {id}, "text": {"A pub\n"}, "message": {msg}, "block": {"1"}, "generate": {"1"}, "preset": {"default"}, "size": {"608x800"}}
	if rec := c.act("/prompts", now); rec.Code != 200 || rec.Header().Get("HX-Redirect") != "" {
		t.Errorf("%d %v", rec.Code, rec.Header())
	}
	js, _ := st.QueuedJobs()
	if len(js) != 1 || js[0].Lane != store.LanePriority || !strings.Contains(string(js[0].Params), `"size":"608x800"`) {
		t.Errorf("%+v", js)
	}
	ps, _ = st.Prompts(f.ID)
	if n := len(ps); n != 3 || ps[2].Latest.Number != 1 || ps[2].Latest.Source != "ai" || ps[2].PresetName.String != "default" {
		t.Errorf("%d %+v", n, ps[n-1])
	}
	drain(s)
	must(t, c.get(made), 200, "1 image<", "data-madepic")
	now.Set("preset", "gone")
	must(t, c.act("/prompts", now), 400, "no such model preset")
	if err := st.DeletePrompt(ps[2].ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeletePrompt(ps[1].ID); err != nil {
		t.Fatal(err)
	}
	if body := must(t, c.get(made), 200, `class="made"`); strings.Contains(body, "madep") {
		t.Error("it is gone")
	}
	// The chat goes, the prompt stays.
	must(t, c.act("/prompts", url.Values{"folder": {id}, "text": {"A pub"}, "message": {msg}, "block": {"1"}}), 204)
	must(t, c.act("/chats/"+chat+"/delete", nil), 204)
	if ps, _ = st.Prompts(f.ID); len(ps) != 2 {
		t.Errorf("%d prompts", len(ps))
	}
	must(t, c.act("/prompts", url.Values{"folder": {"99"}, "text": {"x"}}), 404)
}

// "Let's discuss this": a chat that begins with the prompt and what the AI made of it.
func TestDiscuss(t *testing.T) {
	s, st, c, fake := aiServer(t)
	f, _ := st.CreateFolder(0, "f")
	p, _, _ := newPrompt(st, f.ID, "A possum.")
	pid := itoa(p.ID)
	path := "/prompts/" + pid + "/ai/discuss"
	must(t, c.act(path, url.Values{"text": {"A possum."}}), 404) // no answer yet
	must(t, c.act("/prompts/"+pid+"/ai/ask", url.Values{"text": {"A possum."}, "request": {"at night\nin a pub"}}), 200)
	fake.answer = "A possum at night."
	drain(s)
	must(t, c.get("/col/aibar?prompt="+pid), 200, "Let's discuss this")
	for range 2 { // as often as one likes
		rec := c.act(path, url.Values{"text": {"A possum,\r\n with a hat."}})
		must(t, rec, 204)
		list, _ := st.Chats()
		if q := rec.Header().Get("HX-Redirect"); !strings.HasSuffix(q, "chat="+itoa(list[0].ID)) || list[0].Personality != "Good bloke" || list[0].Title != "A possum," {
			t.Fatalf("%q %+v", q, list[0])
		}
		ms, _ := st.ChatMessages(list[0].ID)
		body := must(t, c.get("/?chat="+itoa(list[0].ID)), 200, "<code>A possum,\n with a hat.</code>", "at night<br>in a pub", "<code>A possum at night.</code>", `id="made`+itoa(ms[0].ID)+`-0"`, "prompt="+pid)
		if strings.Contains(body, "data-busy") || len(ms) != 1 {
			t.Error("it asks the model already")
		}
	}
	if d, _ := st.Prompt(p.ID); !d.Proposal.Valid || d.DraftText.String != "A possum,\n with a hat." {
		t.Errorf("%+v", d)
	}
	list, _ := st.Chats()
	must(t, c.act("/chats/"+itoa(list[0].ID)+"/send", url.Values{"text": {"Two hats"}}), 200)
	drain(s)
	if ms := fake.chats[len(fake.chats)-1].Messages; len(ms) != 4 || ms[1].Role != "user" || ms[2].Role != "assistant" || ms[3].Content != "Two hats" {
		t.Errorf("%+v", ms)
	}
}
