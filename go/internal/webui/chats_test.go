package webui

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

func TestChats(t *testing.T) {
	s, st, c, fake := aiServer(t)
	must(t, c.get("/?chats"), 200, `class="chatmodel"`, ">chat-model</span>", `id="chatpage"`, "+ New chat", `id="chatin-0"`, `hx-post="/chats"`, ">Chats</a>")
	must(t, c.act("/chats", url.Values{"text": {"  \r\n"}}), 400, "Type a question first.")

	// A new chat: the question at once, its title the first line, the answer queued.
	rec := c.act("/chats", url.Values{"text": {"How do raccoons wash food?\r\nBriefly."}})
	must(t, rec, 204)
	list, _ := st.Chats()
	if len(list) != 1 || list[0].Title != "How do raccoons wash food?" || !strings.Contains(rec.Header().Get("HX-Redirect"), "chat="+itoa(list[0].ID)) {
		t.Fatalf("%+v %v", list, rec.Header())
	}
	id := itoa(list[0].ID)
	q := "?chat=" + id
	j, _ := st.LastChatJob(list[0].ID)
	if j.PromptID.Valid || string(j.Params) != `{"task":"chat","chat_id":`+id+`}` {
		t.Errorf("job %+v %s", j, j.Params)
	}
	body := must(t, c.get("/"+q), 200, "How do raccoons wash food?\nBriefly.", `class="cmsg assistant cwait"`, "data-busy", `data-stopjob="`+itoa(j.ID)+`"`, `id="chatin-`+id+`"`)
	if strings.Contains(body, `class="strip`) {
		t.Error("the history strip on the chat page")
	}
	must(t, c.get("/dlg/queue"), 200, "How do raccoons wash food?")
	must(t, c.act("/chats/"+id+"/send", url.Values{"text": {"More?"}}), 409, "Wait for the answer first.")

	// The answer comes whole, as Markdown.
	fake.answer = "They **dunk** it. <b>no</b>"
	drain(s)
	body = must(t, c.get("/col/chatlog"+q), 200, "They <strong>dunk</strong> it. &lt;b&gt;no&lt;/b&gt;", "data-copytext")
	if strings.Contains(body, "data-busy") || strings.Contains(body, "cwait") {
		t.Error("still waiting")
	}
	sys := fake.chats[len(fake.chats)-1].Messages
	if len(sys) != 2 || sys[0].Role != "system" || !strings.Contains(sys[0].Content.(string), "Sloppator") || sys[1].Content != "How do raccoons wash food?\nBriefly." {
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
