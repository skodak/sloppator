package store

import (
	"errors"
	"testing"
)

func TestChats(t *testing.T) {
	s := openTest(t)
	c, err := s.CreateChat(" Possum recipes ", "")
	if err != nil || c.Title != "Possum recipes" {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := s.AddChatMessage(c.ID, RoleUser, "How do possums wash food?\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddChatMessage(c.ID, RoleAssistant, "They **dunk** it."); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddChatMessage(c.ID, "system", "x"); err == nil {
		t.Error("a system message")
	}
	if _, err := s.AddChatMessage(999, RoleUser, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no chat: %v", err)
	}
	ms, err := s.ChatMessages(c.ID)
	if err != nil || len(ms) != 2 || ms[0].Text != "How do possums wash food?\n" || ms[1].Role != RoleAssistant {
		t.Fatalf("%+v %v", ms, err)
	}
	other, _ := s.CreateChat("Other", "Dry")
	list, _ := s.Chats()
	if len(list) != 2 || list[0].ID != other.ID || list[1].Messages != 2 {
		t.Errorf("list %+v", list)
	}
	s.AddChatMessage(c.ID, RoleUser, "And then?")
	if list, _ = s.Chats(); list[0].ID != c.ID {
		t.Errorf("newest message first: %+v", list)
	}

	// Search: a message, the title; renamed, the old title is gone.
	res, err := s.Search("dunk", 10)
	if err != nil || len(res.Chats) != 1 || res.Chats[0].ID != c.ID || res.Chats[0].MessageID != ms[1].ID || res.Chats[0].Title != "Possum recipes" {
		t.Fatalf("%+v %v", res.Chats, err)
	}
	if res, _ = s.Search("recipes", 10); len(res.Chats) != 1 || res.Chats[0].MessageID != 0 {
		t.Errorf("title %+v", res.Chats)
	}
	if err := s.RenameChat(c.ID, "Washing"); err != nil {
		t.Fatal(err)
	}
	if res, _ = s.Search("recipes", 10); len(res.Chats) != 0 {
		t.Errorf("old title %+v", res.Chats)
	}

	// A waiting job goes with the chat; the index too.
	if _, err := s.Enqueue(LaneChat, []NewJob{{Params: map[string]any{"task": "chat", "chat_id": c.ID}}}); err != nil {
		t.Fatal(err)
	}
	if j, err := s.LastChatJob(c.ID); err != nil || j.State != JobQueued {
		t.Errorf("%+v %v", j, err)
	}
	if _, err := s.LastChatJob(other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("other chat's job: %v", err)
	}
	if err := s.DeleteChat(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Chat(c.ID); !errors.Is(err, ErrNotFound) {
		t.Error("still there")
	}
	if js, _ := s.QueuedJobs(); len(js) != 0 {
		t.Errorf("jobs %+v", js)
	}
	if res, _ = s.Search("dunk", 10); !res.Empty() {
		t.Errorf("found deleted %+v", res)
	}
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM search WHERE kind IN ('chat', 'chattitle')`).Scan(&n)
	if n != 1 { // the other chat's title
		t.Errorf("index rows %d", n)
	}
	if err := s.DeleteChat(c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("twice: %v", err)
	}
}
