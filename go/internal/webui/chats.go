package webui

// Chats with the chat model, not about images: a page beside the folders (?chats,
// ?chat=ID), the list on the left, the open chat on the right. A question is stored at
// once and queued in the chat lane; the whole answer comes as the next message.

import (
	"errors"
	"net/http"
	"strings"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/store"
)

// chatView is the chat page.
type chatView struct {
	List     []store.Chat
	Chat     *store.Chat // nil: a new one
	Messages []store.ChatMessage
	Wait     *chatWait // an answer waited for, or how the last one failed
	Model    string    // the chat model that answers now
}

// chatWait is the state of the answer to the last question.
type chatWait struct {
	JobID   int64
	Busy    bool   // waiting or running: Send waits
	Stage   string // the slop word while it runs
	LoadPct int    // the chat model's load, 0-100; -1 = none
	Started string // when it was queued or started, for the counting seconds
	Failed  string // the error of the last try
	Stopped bool   // stopped or cancelled before it answered
}

func (s *Server) chatView(v *view) error {
	cv := &chatView{Model: s.cfg().Chat.Model}
	var err error
	if cv.List, err = s.st.Chats(); err != nil {
		return err
	}
	v.Chat = cv
	if v.Sel.Chat == 0 {
		return nil
	}
	c, err := s.st.Chat(v.Sel.Chat)
	if errors.Is(err, store.ErrNotFound) {
		v.Sel.Chat = 0
		return nil
	} else if err != nil {
		return err
	}
	cv.Chat = &c
	if cv.Messages, err = s.st.ChatMessages(c.ID); err != nil {
		return err
	}
	cv.Wait, err = s.chatWaitOf(c.ID, cv.Messages)
	return err
}

// chatWaitOf tells about the answer to the last question; nil when there is nothing to say.
func (s *Server) chatWaitOf(chatID int64, ms []store.ChatMessage) (*chatWait, error) {
	j, err := s.st.LastChatJob(chatID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	asked := len(ms) > 0 && ms[len(ms)-1].Role == store.RoleUser // no answer after it yet
	w := &chatWait{JobID: j.ID, Started: j.Created, LoadPct: -1}
	switch j.State {
	case store.JobQueued:
		w.Busy, w.Stage = true, "Waiting for its turn"
	case store.JobRunning:
		w.Busy, w.Stage, w.Started = true, "Starting", j.Started
		if run := s.runningItem(s.chatRunner); run != nil && run.ID == j.ID && run.Stage != "" {
			w.Stage, w.LoadPct = run.Stage, run.LoadPct
		}
	case store.JobFailed:
		if !asked {
			return nil, nil
		}
		w.Failed = j.Error
		if w.Failed == "" {
			w.Failed = "it failed"
		}
	case store.JobCancelled:
		if !asked {
			return nil, nil
		}
		w.Stopped = true
	default:
		return nil, nil
	}
	return w, nil
}

// chatText is what was typed: line breaks as \n, refused when empty.
func chatText(r *http.Request) (string, error) {
	text := strings.ReplaceAll(r.PostFormValue("text"), "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return "", errors.New("Type a question first.")
	}
	return text, nil
}

// askChat queues the answer to a chat's last question.
func (s *Server) askChat(chatID int64) error {
	if _, err := s.st.Enqueue(store.LaneChat, []store.NewJob{{Params: ai.Spec{Task: ai.Chat, ChatID: chatID}}}); err != nil {
		return err
	}
	s.poke()
	s.hub.notify(event{Topic: evQueue}, event{Topic: evAI, Data: "{}"})
	return nil
}

// handleChatNew starts a chat with its first question; the title is its first line.
func (s *Server) handleChatNew(w http.ResponseWriter, r *http.Request) {
	text, err := chatText(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c, err := s.st.CreateChat(firstWords(ai.Title(text), 60))
	if err == nil {
		_, err = s.st.AddChatMessage(c.ID, store.RoleUser, text)
	}
	if err == nil {
		err = s.askChat(c.ID)
	}
	if err != nil {
		serverError(w, err)
		return
	}
	navigate(w, sel{Chats: true, Chat: c.ID})
}

// handleChatSend adds a question to a chat and answers with its log.
func (s *Server) handleChatSend(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	text, err := chatText(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if wait, err := s.chatWaitOf(id, nil); err != nil {
		serverError(w, err)
		return
	} else if wait != nil && wait.Busy {
		http.Error(w, "Wait for the answer first.", http.StatusConflict)
		return
	}
	if _, err := s.st.AddChatMessage(id, store.RoleUser, text); err != nil {
		fail(w, err)
		return
	}
	if err := s.askChat(id); err != nil {
		serverError(w, err)
		return
	}
	s.chatPart("chatlog")(w, r)
}

// handleChatRetry asks again for the answer to the last question, after a failure or Stop.
func (s *Server) handleChatRetry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ms, err := s.st.ChatMessages(id)
	if err != nil {
		serverError(w, err)
		return
	}
	wait, err := s.chatWaitOf(id, ms)
	switch {
	case err != nil:
		serverError(w, err)
		return
	case len(ms) == 0 || ms[len(ms)-1].Role != store.RoleUser:
		http.Error(w, "The last question has its answer.", http.StatusConflict)
		return
	case wait != nil && wait.Busy:
		http.Error(w, "Wait for the answer first.", http.StatusConflict)
		return
	}
	if err := s.askChat(id); err != nil {
		serverError(w, err)
		return
	}
	s.chatPart("chatlog")(w, r)
}

func (s *Server) handleChatRename(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.st.RenameChat(id, r.PostFormValue("title")); err != nil {
		fail(w, err)
		return
	}
	s.hub.notify(event{Topic: evAI, Data: "{}"}) // the list
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChatDeleteDialog(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	c, err := s.st.Chat(id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = c
	s.render(w, http.StatusOK, "chatdelete", v)
}

func (s *Server) handleChatDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	if err := s.st.DeleteChat(id); err != nil {
		fail(w, err)
		return
	}
	s.chatRunner.stop(s.runningChatJob(id)) // its answer has nowhere to go
	s.poke()
	s.hub.notify(event{Topic: evQueue}, event{Topic: evAI, Data: "{}"})
	navigate(w, sel{Chats: true})
}

// runningChatJob is the id of the running job of a chat, 0 if none.
func (s *Server) runningChatJob(chatID int64) int64 {
	if c := s.chatRunner.current(); c != nil && c.AI.Task == ai.Chat && c.AI.ChatID == chatID {
		return c.Job.ID
	}
	return 0
}

// chatPart renders one region of the chat page.
func (s *Server) chatPart(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := s.baseView(r)
		v.Sel = parseSel(r.URL.Query())
		if id, ok := pathID(r); ok { // after a send: the chat of the path
			v.Sel = sel{Chats: true, Chat: id}
		}
		if err := s.chatView(&v); err != nil {
			serverError(w, err)
			return
		}
		s.render(w, http.StatusOK, name, v)
	}
}
