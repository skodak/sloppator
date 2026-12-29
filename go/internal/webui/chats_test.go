package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

func TestChats(t *testing.T) {
	s, st, c, fake := aiServer(t)
	must(t, c.get("/?chats&personality=bro"), 200, `id="chatllm"`, `<option value="chat-model" title="chat-model" selected>chat-model</option>`, `id="chatpage"`, "</svg> New chat</a>", `id="chatin-0"`, `hx-post="/chats"`, `<span class="lbl">Help</span></a>`)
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
	must(t, c.get("/"+q), 200, `id="chatcards"`) // gone: a new one
	must(t, c.act("/chats/"+id+"/send", url.Values{"text": {"x"}}), 404)
}

// A new chat begins with cards, always in the same order: who is chosen there stays.
func TestChatCards(t *testing.T) {
	s, st, c, fake := aiServer(t)
	body := must(t, c.get("/?chats"), 200, `<a href="/?chats&amp;personality=bloke"`, "<b>Bro</b>", "<b>Support guy</b>", "Regulars", "My mates", "Add a mate")
	if strings.Contains(body, "Best for this") || strings.Contains(body, "data-chatform") || strings.Contains(body, "/delete") {
		t.Error("nobody is the best for nothing, nobody is asked yet, and regulars stay")
	}
	panel := must(t, c.get("/mates/new"), 200, "Start from", "Nothing<span", "Video guy<span", "You are [name]")
	if strings.Contains(panel, "Support guy<span") {
		t.Error("no peeking into his brain")
	}
	must(t, c.act("/mates", url.Values{"name": {""}, "text": {"BAH."}}), 400, "Give your mate a name")
	must(t, c.act("/mates", url.Values{"name": {"Dave <x>"}, "line": {"Says no"}, "text": {"BAH."}}), 204)
	dave := ai.Mates(s.instrDir)[0].ID
	must(t, c.get("/col/chatcards?chats"), 200, "<b>Dave &lt;x&gt;</b><span>Says no</span>", "personality="+dave, `hx-post="/mates/`+dave+`/delete"`)
	must(t, c.get("/mates/"+dave), 200, "BAH.</textarea>", `value="Says no"`)
	must(t, c.get("/mates/bro"), 404)
	must(t, c.act("/mates/bro", url.Values{"name": {"x"}, "text": {"x"}}), 404)
	must(t, c.act("/mates/bro/delete", nil), 400)

	must(t, c.get("/?chats&personality="+dave), 200, `id="chatin-0"`, `name="personality" value="`+dave+`"`, "Talking to: Dave")
	must(t, c.get("/?chats&personality=gone"), 200, `id="chatcards"`)
	must(t, c.act("/chats", url.Values{"text": {"Hi"}, "personality": {dave}}), 204)
	drain(s)
	if sys := fake.chats[len(fake.chats)-1].Messages[0].Content.(string); !strings.Contains(sys, "BAH.") || strings.Contains(sys, "Says no") {
		t.Error(sys)
	}
	list, _ := st.Chats()
	page := "/?chat=" + itoa(list[0].ID)
	must(t, c.act("/mates/"+dave, url.Values{"name": {"David"}, "text": {"BAH!"}}), 204)
	must(t, c.get(page), 200, "Talking to: David<")

	rec := c.act("/mates/"+dave+"/delete", nil)
	must(t, rec, 204)
	must(t, c.get(page), 200, "Talking to: Good bloke (your mate is gone)")
	must(t, c.act("/mates/"+dave, url.Values{"name": {"David"}, "text": {"BAH!"}}), 404)
	var ev struct {
		Gone struct{ Name, Token string } `json:"mig:mategone"`
	}
	if err := json.Unmarshal([]byte(rec.Header().Get("HX-Trigger")), &ev); err != nil || ev.Gone.Name != "David" {
		t.Fatal(err, rec.Header())
	}
	must(t, c.act("/mates-undo/"+ev.Gone.Token, nil), 204)
	must(t, c.act("/mates-undo/"+ev.Gone.Token, nil), 410)
	must(t, c.get(page), 200, "Talking to: David<")

	must(t, c.act("/chats/"+itoa(list[0].ID)+"/pin", url.Values{"on": {"1"}}), 204)
	must(t, c.get("/col/chatlist?chats"), 200, `class="chatrow pinned"`, `value="0" hx-post="/chats/`+itoa(list[0].ID)+`/pin"`)
	must(t, c.act("/chats/999/pin", url.Values{"on": {"1"}}), 404)

	// One without a text is the raw model: it gets nothing but the question, and the answers go on saying so.
	must(t, c.act("/mates", url.Values{"name": {"Nobody"}, "text": {""}}), 204)
	nobody := ai.Mates(s.instrDir)[1].ID
	fake.answer = "A possum."
	must(t, c.act("/chats", url.Values{"text": {"Who are you?"}, "personality": {nobody}}), 204)
	drain(s)
	if ms := fake.chats[len(fake.chats)-1].Messages; len(ms) != 1 || ms[0].Role != "user" || ms[0].Content != "Who are you?" {
		t.Errorf("%+v", ms)
	}
	must(t, c.act("/mates/"+nobody, url.Values{"name": {"Somebody"}, "text": {"BAH."}}), 204)
	list, _ = st.Chats()
	for _, ch := range list {
		body, want := c.get("/?chat="+itoa(ch.ID)).Body.String(), ch.Personality == nobody
		if strings.Contains(body, " (raw)</small>") != want {
			t.Errorf("chat %d: raw should be %v", ch.ID, want)
		}
	}

	// A chat from before the IDs.
	old, _ := st.CreateChat("x", "Video guy")
	must(t, c.get("/?chat="+itoa(old.ID)), 200, "Talking to: Video guy<")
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
	if v, _ := st.LatestRevision(ps[0].Part); v.Text != " A possum,\n\n  at night \n" || v.Source != "ai" || v.Number != 1 {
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
	path := "/parts/" + partOf(pid) + "/ai/discuss"
	must(t, c.act("/parts/999/ai/discuss", nil), 404)
	must(t, c.act("/parts/"+partOf(pid)+"/ai/ask", url.Values{"text": {"A possum."}, "request": {"at night\nin a pub"}}), 200)
	fake.answer = "A possum at night."
	drain(s)
	must(t, c.get("/col/aibar?prompt="+pid), 200, "Let's discuss this")
	for n := range 2 { // as often as one likes
		rec := c.act(path, url.Values{"text": {"A possum,\r\n with a hat."}})
		must(t, rec, 204)
		list, _ := st.Chats()
		if q := rec.Header().Get("HX-Redirect"); !strings.HasSuffix(q, "about="+partOf(pid)+"&chats=") || len(list) != n {
			t.Fatalf("%q %+v", q, list)
		}
		if body := must(t, c.get("/?chats&about="+partOf(pid)), 200, "A possum,\n with a hat.</div>", "at night\nin a pub</div>", "A possum at night.</div>", `value="bloke" class="vcard best" autofocus`); strings.Count(body, "Best for this") != 1 {
			t.Error("one is the best")
		}
		rec = c.act("/chats", url.Values{"about": {partOf(pid)}, "personality": {"bloke"}})
		must(t, rec, 204)
		list, _ = st.Chats()
		if q := rec.Header().Get("HX-Redirect"); !strings.HasSuffix(q, "chat="+itoa(list[0].ID)) || list[0].Personality != "bloke" || list[0].Title != "A possum," {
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

// Another model can answer in the middle of a chat, and must when the one chosen was deleted or the chat got too long for it.
func TestChatModel(t *testing.T) {
	s, st, c := settingsServer(t)
	models := `{"id":"x/small-chat","capabilities":["chat"],"context_length":8000},{"id":"x/big-chat","capabilities":["chat"],"context_length":90112},{"id":"x/pic","capabilities":["image"]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method+r.URL.Path != "GET/v1/models" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"data":[%s]}`, models)
	}))
	defer srv.Close()
	if err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error {
			n.Endpoint, n.Chat = srv.URL, config.Chat{Model: "x/small-chat", Thinking: true}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeMLX{t: t, answer: "Yes."}
	s.SetClient(fake)
	must(t, c.get("/?chats"), 200, `hx-get="/col/chatllm?ask" hx-trigger="load, mig:chatllm`)
	rec := c.get("/col/chatllm?ask")
	if body := must(t, rec, 200, `title="x/small-chat" selected>small-chat<`, `title="x/big-chat">big-chat<`, `hx-trigger="mig:chatllm`); strings.Contains(body, "x/pic") || rec.Header().Get("HX-Trigger") == "" {
		t.Error("only chat models, and the page is told")
	}
	must(t, c.act("/chats", url.Values{"text": {"Hi"}}), 204)
	drain(s)
	list, _ := st.Chats()
	id := itoa(list[0].ID)
	must(t, c.get("/?chat="+id), 200, `title="x/small-chat">small-chat</small>`)

	// Too long: only one with more room.
	fake.fail = fmt.Errorf("%w: 9000 tokens, it takes 8000", mlx.ErrTooLong)
	must(t, c.act("/chats/"+id+"/send", url.Values{"text": {"More"}}), 200)
	drain(s)
	if body := must(t, c.get("/?chat="+id), 200, "too long for this model", `value="x/big-chat" hx-target`, "big-chat (90,000 tokens)"); strings.Contains(body, "Try again") {
		t.Error("the same again is as long")
	}
	fake.fail = nil
	must(t, c.act("/chats/"+id+"/retry", url.Values{"model": {"x/gone"}}), 400)
	must(t, c.act("/chats/"+id+"/retry", url.Values{"model": {"x/big-chat"}}), 200)
	drain(s)
	if got := s.cfg().Chat; got.Model != "x/big-chat" || !got.Thinking || fake.chats[len(fake.chats)-1].Model != "x/big-chat" {
		t.Errorf("%+v", got)
	}
	must(t, c.get("/?chat="+id), 200, `title="x/small-chat">`, `title="x/big-chat">big-chat</small>`)

	// Deleted: mlx-serve would answer with another one and say nothing.
	models = `{"id":"x/small-chat","capabilities":["chat"]}`
	s.models.at = time.Time{}
	asked := len(fake.chats)
	must(t, c.act("/chats/"+id+"/send", url.Values{"text": {"Still there?"}}), 200)
	drain(s)
	if len(fake.chats) != asked {
		t.Error("another model answered")
	}
	must(t, c.get("/?chat="+id), 200, "was deleted from the server", `value="x/small-chat" hx-target`, "Try again", "x/big-chat (not on the server)", `class="none"`)
	must(t, c.act("/chats/model", url.Values{"model": {"x/small-chat"}}), 204)
	must(t, c.act("/chats/"+id+"/retry", nil), 200)
	drain(s)
	if ms, _ := st.ChatMessages(list[0].ID); len(ms) != 6 || ms[5].Model != "x/small-chat" || ms[4].Model != "" {
		t.Errorf("%+v", ms)
	}
	must(t, c.act("/chats/model", url.Values{"model": {""}}), 400)
}

// The alias of a model is where one is chosen, and never under an answer.
func TestChatModelAlias(t *testing.T) {
	s, _, c := settingsServer(t)
	s.cfg().Chat.Model = "x/big-chat"
	s.models.info = mlx.Info{Models: []mlx.Model{{ID: "x/big-chat", Kind: mlx.KindChat, Alias: "littleone"}, {ID: "x/other", Kind: mlx.KindChat}}}
	s.models.at, s.models.endpoint, s.models.key = time.Now(), s.cfg().Endpoint, s.cfg().APIKey
	must(t, c.get("/?settings=server"), 200, `value="x/big-chat" selected>littleone: `, ">x/other")
	if l := s.chatLLM(); len(l.Options) != 2 || l.Options[0].Label != "littleone" || l.Options[1].Label != "other" {
		t.Errorf("in the chats: %+v", l.Options)
	}
	if by := (chatMessage{ChatMessage: store.ChatMessage{Model: "x/big-chat"}}).By(); by != "big-chat" {
		t.Errorf("under an answer: %s", by)
	}
}

// A song from a chat, and a chat about a song.
func TestChatSongs(t *testing.T) {
	s, st, c := settingsServer(t)
	s.cfg().Endpoint = "http://mlx"
	s.cfg().Chat.Model = "talker"
	s.cfg().Presets = map[string]config.Preset{"default": {Model: "qwen"}, "ace": {Media: config.Music, Model: "x/ACE-Step-1.5"}, "heart": {Media: config.Music, Model: "x/HeartMuLa-3B"}}
	s.cfg().Defaults = map[string]string{config.Music: "ace"}
	fake := &fakeMLX{t: t, png: pngBytes(t)}
	s.SetClient(fake)
	f, _ := st.CreateFolder(0, "F")
	const song = "polka, tuba\n\n[verse]\nThe lid"
	chat, _ := st.CreateChat("Songs", "composer")
	_, _ = st.AddChatMessage(chat.ID, store.RoleUser, "a song")
	m, err := st.AddChatAnswer(chat.ID, "Tin.\n\n```song\n"+song+"\n```\n\n```\nA cat.\n```", "talker")
	if err != nil {
		t.Fatal(err)
	}
	page := must(t, c.get("/?chat="+itoa(chat.ID)), 200, `<div class="mdcode" data-song>`, `<div class="mdcode"><pre>`, `data-nfkind="music" aria-pressed="false">Music<`, `data-nfset="music" data-default="ace"`, "Talking to: Composer guy<")
	if strings.Contains(page, `data-nfkind="video"`) || strings.Contains(page, "data-nfsecs") {
		t.Error("no video model, and no lengths of songs")
	}
	v := url.Values{"folder": {itoa(f.ID)}, "text": {song}, "message": {itoa(m.ID)}, "block": {"0"}, "media": {"music"}, "generate": {"1"}}
	for text, want := range map[string]string{"[verse]\nLa": "style is missing", "polka": "always sings"} {
		bad := url.Values{"folder": v["folder"], "text": {text}, "media": v["media"], "generate": {"1"}, "message": v["message"], "block": {"0"}, "preset": {"heart"}}
		must(t, c.act("/prompts", bad), 400, want)
	}
	if ps, _ := st.Prompts(f.ID); len(ps) != 0 {
		t.Error("a prompt was made for a song that cannot be")
	}
	must(t, c.act("/prompts", v), 200)
	drain(s)
	ps, _ := st.Prompts(f.ID)
	if len(ps) != 1 || !ps[0].Music() || len(fake.sounds) != 1 || fake.sounds[0].Prompt != "polka, tuba" || fake.sounds[0].Lyrics != "[verse]\nThe lid" || fake.sounds[0].Seconds != 60 {
		t.Fatalf("%+v %+v", ps, fake.sounds)
	}
	must(t, c.get("/col/chatmade?chat="+itoa(chat.ID)+"&message="+itoa(m.ID)+"&block=0"), 200, "1 song<", "playmark", "Open it in its prompt")
	if body := c.get("/col/chatstarts?chat=" + itoa(chat.ID)).Body.String(); strings.Contains(body, "data-nfstart") {
		t.Error("a video cannot begin with a song")
	}

	pid := itoa(ps[0].ID)
	page = must(t, c.get("/?folder="+itoa(f.ID)+"&prompt="+pid), 200, ">Ask for help<")
	if strings.Contains(page, `id="helpbtn" hidden`) {
		t.Error("no help for a song")
	}
	must(t, c.act("/parts/"+partOf(pid)+"/ai/discuss", url.Values{"text": {song}}), 204)
	must(t, c.get("/?chats&about="+partOf(pid)), 200, `value="composer" class="vcard best" autofocus`)
	a, err := s.talkAbout(ps[0].Part)
	if err != nil || !strings.Contains(a.opening("composer"), "Your song:\n\n```song\n"+song+"\n```") {
		t.Errorf("%v %+v", err, a)
	}
}
