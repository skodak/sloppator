package store

import (
	"database/sql"
	"errors"
	"testing"
)

func TestAsks(t *testing.T) {
	st := openTest(t)
	f, err := st.CreateFolder(0, "f")
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := newPrompt(st, f.ID, "A cat.")
	if err != nil {
		t.Fatal(err)
	}
	add := func(kind, request, outcome string) int64 {
		t.Helper()
		id, err := st.AddAsk(Ask{PromptID: sql.NullInt64{Int64: p.ID, Valid: true}, Kind: kind, Task: "improve", Request: request,
			BaseText: "A cat.", Answer: "A cat at night.", ImageID: 99, Model: "m", Outcome: outcome, Asked: now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := add(AskPrompt, "at night", AskWaiting)
	add(AskEdit, "at night", AskDiscarded)
	add(AskPrompt, "a dog", AskDiscarded)
	last := add(AskPrompt, "at night", AskDiscarded)

	if err := st.SetProposal(p.Part, "A cat at night.", ProposalMeta{AskID: first}); err != nil {
		t.Fatal(err)
	}
	if err := st.AcceptProposal(p.Part, "A cat.", "A cat at night.", "ai", "at night"); err != nil {
		t.Fatal(err)
	}
	list, err := st.AskedList(10)
	if err != nil || len(list) != 3 {
		t.Fatalf("%+v %v", list, err)
	}
	if a := list[0]; a.ID != last || a.Uses != 2 || a.Accepted != 1 || a.Kind != AskPrompt || a.Request != "at night" {
		t.Errorf("%+v", a)
	}
	uses, err := st.AskUses(last, 10)
	if err != nil || len(uses) != 2 || uses[1].Rev != 2 || uses[1].Outcome != AskAccepted || uses[1].FolderID != f.ID || uses[0].ImageID != 0 {
		t.Fatalf("%+v %v", uses, err)
	}

	// The questions outlive the prompt (here gone with its folder), its texts do not.
	if err := st.DeleteFolder(f.ID); err != nil {
		t.Fatal(err)
	}
	uses, err = st.AskUses(last, 10)
	if err != nil || len(uses) != 2 {
		t.Fatalf("%+v %v", uses, err)
	}
	for _, u := range uses {
		if u.PromptID.Valid || u.BaseText != "" || u.Answer != "" || u.Request != "at night" {
			t.Errorf("after the delete: %+v", u)
		}
	}
	if err := st.DeleteAsked(last); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AskUses(first, 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
	if n, _ := st.CountAsks(); n != 2 {
		t.Errorf("%d left", n)
	}
	if err := st.ClearAsks(); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.CountAsks(); n != 0 {
		t.Errorf("%d left", n)
	}
}
