package webui

// Chats with the chat model, not about images: a page beside the folders (?chats,
// ?chat=ID), the list on the left, the open chat on the right. A question is stored at
// once and queued in the chat lane; the whole answer comes as the next message.

import (
	"cmp"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

type chatView struct {
	List     []store.Chat
	Chat     *store.Chat // nil: a new one
	Messages []chatMessage
	Wait     *chatWait   // an answer waited for, or how the last one failed
	Model    string      // the chat model that answers now
	Makes    []chatMakes // what "New prompt from this" can make
	Voices   []string    // the personalities to choose from
	Voice    string      // the one of this chat; for a new one that of the last one started
}

// chatMakes is what the panel offers for images or for videos.
type chatMakes struct {
	Media   string
	Presets []string
	Default string // the model preset of folders without one
	Sizes   []sizeGroup
	Lengths []int // of a video, in seconds
}

func (s *Server) chatMakes() []chatMakes {
	cfg := s.cfg()
	image := chatMakes{config.Image, cfg.PresetsFor(config.Image), cfg.DefaultName(config.Image), sizeGroups(cfg.SizeList()), nil}
	video := chatMakes{config.Video, cfg.PresetsFor(config.Video), cfg.DefaultName(config.Video), sizeGroups(gen.VideoSizes(cfg.SizeList())), view{}.Lengths()}
	if len(video.Presets) == 0 {
		return []chatMakes{image}
	} else if len(image.Presets) == 0 {
		return []chatMakes{video}
	}
	return []chatMakes{image, video}
}

// chatMessage is a message, an answer cut after each of its code blocks.
type chatMessage struct {
	store.ChatMessage
	Parts []chatPart
}

type chatPart struct {
	HTML template.HTML
	Made *chatMade // the prompts made from the block at its end, nil = none
}

// chatMade are the prompts made from one code block, a region of its own on the page.
type chatMade struct {
	Chat, Message int64
	Block         int
	Prompts       []madePrompt
}

type madePrompt struct {
	store.PromptSummary
	Path  string        // of its folder
	Image int64         // the one of Thumb, 0 = none
	Plays time.Duration // how long that plays, when it is a video
}

// chatMade finds what was made from the code blocks of a chat, by message and block.
func (s *Server) chatMade(chatID int64) (map[[2]int64]*chatMade, error) {
	ps, err := s.st.ChatPrompts(chatID)
	if err != nil {
		return nil, err
	}
	out := map[[2]int64]*chatMade{}
	for _, p := range ps {
		path, err := s.st.FolderPath(p.FolderID)
		if err != nil {
			return nil, err
		}
		k := [2]int64{p.MessageID, int64(p.Block)}
		if out[k] == nil {
			out[k] = &chatMade{Chat: chatID, Message: p.MessageID, Block: p.Block}
		}
		m := madePrompt{PromptSummary: p.PromptSummary, Path: path}
		if p.Thumb != "" {
			img, err := s.st.ImageByUUID(p.Thumb)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			if m.Image = img.ID; img.Video() {
				m.Plays = img.Length
			}
		}
		out[k].Prompts = append(out[k].Prompts, m)
	}
	return out, nil
}

// handleChatMade refreshes the prompts under one code block.
func (s *Server) handleChatMade(w http.ResponseWriter, r *http.Request) {
	n := func(name string) int64 {
		id, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
		return id
	}
	all, err := s.chatMade(n("chat"))
	if err != nil {
		serverError(w, err)
		return
	}
	m := all[[2]int64{n("message"), n("block")}]
	if m == nil { // all deleted
		m = &chatMade{Chat: n("chat"), Message: n("message"), Block: int(n("block"))}
	}
	v := s.baseView(r)
	v.Dialog = m
	s.render(w, http.StatusOK, "chatmade", v)
}

// chatStart is an image a video made from a chat can begin with, or a video it can go on from.
type chatStart struct {
	store.Image
	Size   string // of the new video: the nearest shape, or that of the video
	Folder int64
}

type chatStarts struct{ Images, Videos []chatStart }

// maxChatStarts is how many images of a chat are offered, and how many videos.
const maxChatStarts = 60

// handleChatStarts shows the images made from a chat, for a video to begin with, and the videos to go on
// from: those of the newest prompt first, of each the starred one first. The first is chosen.
func (s *Server) handleChatStarts(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("chat"), 10, 64)
	ps, err := s.st.ChatPrompts(id)
	if err != nil {
		serverError(w, err)
		return
	}
	var out chatStarts
	seen := map[int64]bool{}
	for _, p := range slices.Backward(ps) {
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		imgs, err := s.st.Images(p.ID)
		if err != nil {
			serverError(w, err)
			return
		}
		slices.SortStableFunc(imgs, func(a, b store.Image) int {
			switch {
			case a.Favorite == b.Favorite:
				return cmp.Compare(b.ID, a.ID)
			case a.Favorite:
				return -1
			}
			return 1
		})
		for _, img := range imgs {
			switch {
			case img.Origin == "start":
			case img.Video():
				if len(out.Videos) < maxChatStarts {
					out.Videos = append(out.Videos, chatStart{img, img.Size, p.FolderID})
				}
			case len(out.Images) < maxChatStarts:
				out.Images = append(out.Images, chatStart{img, s.videoSize(&img, nil), p.FolderID})
			}
		}
	}
	v := s.baseView(r)
	v.Dialog = out
	s.render(w, http.StatusOK, "chatstarts", v)
}

// chatWait is the state of the answer to the last question.
type chatWait struct {
	JobID   int64
	Busy    bool   // waiting or running: Send waits
	Stage   string // the slop word while it runs
	Partial string // the answer so far
	LoadPct int    // the chat model's load, 0-100; -1 = none
	Started string // when it was queued or started, for the counting seconds
	Failed  string // the error of the last try
	Stopped bool   // stopped or cancelled before it answered
}

func (s *Server) chatView(v *view) error {
	cv := &chatView{Model: s.cfg().Chat.Model, Makes: s.chatMakes()}
	var err error
	if cv.List, err = s.st.Chats(); err != nil {
		return err
	}
	v.Chat = cv
	cv.Voices = ai.Personalities(s.instrDir)
	last, err := s.st.LastPersonality()
	if err != nil {
		return err
	}
	if v.Sel.Voice != "" {
		last = v.Sel.Voice
	}
	cv.Voice = ai.PersonalityName(s.instrDir, last) // of a new chat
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
	cv.Voice = ai.PersonalityName(s.instrDir, c.Personality)
	ms, err := s.st.ChatMessages(c.ID)
	if err != nil {
		return err
	}
	made, err := s.chatMade(c.ID)
	if err != nil {
		return err
	}
	for _, m := range ms {
		cm := chatMessage{ChatMessage: m}
		if m.Role == store.RoleAssistant {
			for i, h := range markdownBlocks(m.Text) {
				cm.Parts = append(cm.Parts, chatPart{h, made[[2]int64{m.ID, int64(i)}]})
			}
		}
		cv.Messages = append(cv.Messages, cm)
	}
	cv.Wait, err = s.chatWaitOf(c.ID, ms)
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
			w.Stage, w.LoadPct, w.Partial = run.Stage, run.LoadPct, run.Partial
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
	c, err := s.st.CreateChat(firstWords(ai.Title(text), 60), ai.PersonalityName(s.instrDir, r.PostFormValue("personality")))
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
		if name == "chatwait" && (v.Chat.Wait == nil || !v.Chat.Wait.Busy) {
			w.WriteHeader(http.StatusNoContent) // done: it stays until the log brings the answer
			return
		}
		s.render(w, http.StatusOK, name, v)
	}
}

// fenced is text as a code block. Its lines stay as they are.
func fenced(text string) string {
	fence := "```"
	if strings.Contains(text, fence) {
		fence = "~~~"
	}
	return fence + "\n" + text + "\n" + fence
}

// discussOpening is how the good bloke begins a chat about a prompt and what the AI made of
// it: said at once, not by the model, which reads it as its own words. An empty prompt has
// no block.
func discussOpening(text string, p store.Proposal) string {
	var b strings.Builder
	b.WriteString("Righto, let's have a look at this one.")
	if text != "" {
		b.WriteString(" Your prompt:\n\n" + fenced(text))
	}
	if q := strings.TrimSpace(p.Meta.Request); q != "" {
		b.WriteString("\n\nYou asked for this:\n\n> " + strings.ReplaceAll(q, "\n", "\n> "))
	}
	b.WriteString("\n\nAnd the AI came up with:\n\n" + fenced(p.Text) + "\n\nWhat do you want to change then?")
	return b.String()
}

// handleAIDiscuss begins a chat about a prompt and the answer that waits there, which stays.
func (s *Server) handleAIDiscuss(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.Prompt(id)
	var answer store.Proposal
	if err == nil {
		answer, err = s.st.GetProposal(id)
	}
	if err != nil {
		fail(w, err)
		return
	}
	if p.Edits() {
		http.Error(w, "The text of an edit does not describe a picture.", http.StatusBadRequest)
		return
	}
	text := answer.Meta.BaseText
	if edited := formText(r); r.PostForm.Has("text") {
		text = edited
		if _, err := s.st.SaveDraft(id, text); err != nil { // the page goes away
			serverError(w, err)
			return
		}
	}
	if strings.TrimSpace(text) == "" {
		text = ""
	}
	title := p.Title
	if title == "" {
		title = firstWords(ai.Title(cmp.Or(text, answer.Text)), 60)
	}
	c, err := s.st.CreateChat(title, ai.DefaultPersonality)
	if err != nil {
		serverError(w, err)
		return
	}
	m, err := s.st.AddChatMessage(c.ID, store.RoleAssistant, discussOpening(text, answer))
	if err == nil && text != "" {
		err = s.st.ShowPrompt(m.ID, 0, id)
	}
	if err != nil {
		serverError(w, err)
		return
	}
	s.hub.notify(event{Topic: evAI, Data: "{}"}) // the list
	navigate(w, sel{Chats: true, Chat: c.ID})
}
