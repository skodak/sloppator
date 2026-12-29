package webui

// Chats with the chat model, not about images: a page beside the folders (?chats,
// ?chat=ID), the list on the left, the open chat on the right. A question is stored at
// once and queued in the chat lane; the whole answer comes as the next message.

import (
	"cmp"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/setup"
	"github.com/skodak/sloppator/go/internal/store"
)

type chatView struct {
	List     []store.Chat
	Chat     *store.Chat // nil: a new one
	Messages []chatMessage
	Wait     *chatWait // an answer waited for, or how the last one failed
	LLM      chatLLM
	Makes    []chatMakes // what "New prompt from this" can make
	Voice    *ai.Mate    // who answers in this chat; nil: nobody is chosen yet, a new one begins with the cards
	Gone     bool        // the one it began with is deleted
	Regulars []ai.Mate   // the cards
	Mates    []ai.Mate   // the user's own ones
	Best     string      // the ID of the one for what the chat is about
	About    *chatAbout  // what a new one is to be about, nil = nothing
}

// chatMakes is what the panel offers for images, for videos or for songs.
type chatMakes struct {
	Media   string
	Presets []string
	Default string // the model preset of folders without one
	Sizes   []sizeGroup
	Lengths []int // of a video, in seconds
}

// mateCard is what a card shows.
type mateCard struct {
	ai.Mate
	Best  bool // for what the chat is about
	About bool // the click makes a chat about a prompt
}

func (cv chatView) Card(m ai.Mate) mateCard {
	return mateCard{m, m.ID == cv.Best, cv.About != nil && !cv.About.Empty()}
}

// chatAbout is a prompt to talk about: its text as it is in the editor, and the answer of Ask AI that waits there.
type chatAbout struct {
	Prompt store.Prompt
	Text   string // "" = none yet
	Answer store.Proposal
	Begins bool // it is a video with an image to begin with, which shows the looks already
}

// Empty tells that there is nothing to show: it only says who is the best for it.
func (a chatAbout) Empty() bool { return a.Text == "" && a.Answer.Text == "" }

func (s *Server) talkAbout(part store.PartID) (*chatAbout, error) {
	p, err := s.st.PromptOfPart(part)
	if err != nil {
		return nil, err
	}
	if p.Edits() {
		return nil, errors.New("the text of an edit does not describe a picture")
	}
	if p.Audio() && !p.Music() {
		return nil, errors.New("nobody here knows about sounds yet")
	}
	a := &chatAbout{Prompt: p, Text: p.DraftText.String}
	if !p.DraftText.Valid {
		if rev, err := s.st.LatestRevision(p.Part); err == nil {
			a.Text = rev.Text
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	if strings.TrimSpace(a.Text) == "" {
		a.Text = ""
	}
	if p.Video() {
		all, err := s.st.Sources(p.Part)
		if err != nil {
			return nil, err
		}
		name, err := s.effectivePreset(p)
		if err != nil {
			return nil, err
		}
		a.Begins = all.First() != nil && !gen.TakesPictures(s.cfg().Presets[name])
	}
	if a.Answer, err = s.st.GetProposal(p.Part); err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	return a, nil
}

func (s *Server) chatMakes() []chatMakes {
	cfg := s.cfg()
	image := chatMakes{config.Image, cfg.PresetsFor(config.Image), cfg.DefaultName(config.Image), sizeGroups(cfg.SizeList()), nil}
	video := chatMakes{config.Video, cfg.PresetsFor(config.Video), cfg.DefaultName(config.Video), sizeGroups(gen.VideoSizes(cfg.SizeList())), view{}.Lengths()}
	// The length of a song follows its lyrics (gen.SongSeconds).
	music := chatMakes{config.Music, cfg.PresetsFor(config.Music), cfg.DefaultName(config.Music), nil, nil}
	var out []chatMakes
	for _, m := range []chatMakes{image, video, music} {
		if len(m.Presets) > 0 {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return []chatMakes{image}
	}
	return out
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
	Plays time.Duration // how long that plays, when it is no image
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
			if m.Image = img.ID; img.Plays() {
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
			case img.Video():
				if len(out.Videos) < maxChatStarts {
					out.Videos = append(out.Videos, chatStart{img, img.Size, p.FolderID})
				}
			case img.Audio():
			case len(out.Images) < maxChatStarts:
				out.Images = append(out.Images, chatStart{img, gen.VideoSizeLike(img.Size, s.cfg().SizeList()), p.FolderID})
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
	// Another model can go on: this one was deleted, or the chat got too long for it.
	Gone, Full bool
	Others     []modelOption
}

// chatLLM is the chat model that answers now, with the others to choose from: the one of Settings, for all.
type chatLLM struct {
	Model   string
	Options []modelOption
	Missing bool // the server does not have it
	Ask     bool // the list is old: the page asks for a new one
}

func (s *Server) chatLLM() chatLLM {
	info, why, at := s.lastInfo()
	known := why == "" && !at.IsZero()
	l := chatLLM{Model: s.cfg().Chat.Model, Ask: time.Since(at) > modelListAge}
	models := info.Of(mlx.KindChat)
	l.Options = modelOptions(models, l.Model, known)
	for i, o := range l.Options { // short, as there is little room; Settings shows all
		for _, m := range models {
			if m.ID == o.ID {
				l.Options[i].Label = nickName(m)
				if m.Bytes > 0 {
					l.Options[i].Label += fmt.Sprintf(" (%.1f GB)", float64(m.Bytes)/1e9)
				}
			}
		}
	}
	l.Missing = l.Model != "" && known && len(info.Models) > 0 && !info.Has(l.Model)
	return l
}

// handleChatLLM shows the choice of the chat model, with "ask" after asking the server.
func (s *Server) handleChatLLM(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("ask") {
		s.askInfo(r.Context())
		trigger2(w, "mig:chatllm")
	}
	v := s.baseView(r)
	v.Chat = &chatView{LLM: s.chatLLM()}
	v.Chat.LLM.Ask = false
	s.render(w, http.StatusOK, "chatllm", v)
}

// setChatModel chooses the chat model, and leaves its other settings.
func (s *Server) setChatModel(model string) error {
	if info, why, at := s.lastInfo(); why == "" && !at.IsZero() && !info.Has(model) {
		return errors.New("the server does not have that model")
	}
	return s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error { n.Chat.Model = model; return nil })
	})
}

func (s *Server) handleChatModel(w http.ResponseWriter, r *http.Request) {
	model := r.PostFormValue("model")
	if model == "" {
		http.Error(w, "Choose a model.", http.StatusBadRequest)
		return
	}
	if err := s.setChatModel(model); err != nil {
		fail(w, err)
		return
	}
	trigger2(w, "mig:chatllm")
	w.WriteHeader(http.StatusNoContent)
}

// roomier are the models to go on with: all but this one, and when the chat is too long for it only those that
// take more, or do not say.
func (s *Server) roomier(full bool) []modelOption {
	info, _, _ := s.lastInfo()
	models, now := info.Of(mlx.KindChat), s.cfg().Chat.Model
	room := 0
	for _, m := range models {
		if m.ID == now {
			room = m.Context
		}
	}
	var out []modelOption
	for _, m := range models {
		if m.ID == now || full && m.Context > 0 && m.Context <= room {
			continue
		}
		label := nickName(m)
		if full && m.Context > 0 {
			label += fmt.Sprintf(" (%d,000 tokens)", m.Context/1000)
		}
		out = append(out, modelOption{ID: m.ID, Label: label})
	}
	return out
}

// nickName is the alias, where the user gave the model one, else shortName. Only to choose from: an alias can
// be another model tomorrow, so nothing is stored or signed with it.
func nickName(m mlx.Model) string {
	return cmp.Or(m.Alias, shortName(m.ID))
}

// By names the model that wrote an answer, for people.
func (m chatMessage) By() string {
	id, raw := strings.CutSuffix(m.Model, rawMark)
	if raw {
		return shortName(id) + rawMark
	}
	return shortName(id)
}

// shortName is the name of a model for people, or the last part of its id.
func shortName(id string) string {
	return cmp.Or(setup.Label(id), id[strings.LastIndex(id, "/")+1:])
}

func (s *Server) chatView(v *view) error {
	cv := &chatView{LLM: s.chatLLM(), Makes: s.chatMakes()}
	var err error
	if cv.List, err = s.st.Chats(); err != nil {
		return err
	}
	v.Chat = cv
	cards := func() error {
		if m, ok := ai.FindMate(s.instrDir, v.Sel.Voice); ok {
			cv.Voice, v.Sel.Voice = &m, m.ID
			return nil
		} else if v.Sel.About != 0 {
			if cv.About, err = s.talkAbout(v.Sel.About); errors.Is(err, store.ErrNotFound) {
				v.Sel.About = 0
			} else if err != nil {
				return err
			}
		}
		if cv.About != nil {
			cv.Best = ai.Bloke
			if cv.About.Prompt.Video() {
				cv.Best = ai.VideoGuy
			} else if cv.About.Prompt.Music() {
				cv.Best = ai.Composer
			}
		}
		cv.Regulars, cv.Mates = ai.Regulars(), ai.Mates(s.instrDir)
		return nil
	}
	if v.Sel.Chat == 0 {
		return cards()
	}
	c, err := s.st.Chat(v.Sel.Chat)
	if errors.Is(err, store.ErrNotFound) {
		v.Sel.Chat = 0
		return cards()
	} else if err != nil {
		return err
	}
	cv.Chat = &c
	voice, ok := ai.FindMate(s.instrDir, c.Personality)
	if cv.Gone = !ok; !ok {
		voice = ai.MateOf(s.instrDir, c.Personality)
	}
	cv.Voice = &voice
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
		w.Gone, w.Full = strings.Contains(w.Failed, notThere), strings.HasPrefix(w.Failed, mlx.ErrTooLong.Error())
		if w.Gone || w.Full {
			w.Others = s.roomier(w.Full)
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

// handleChatNew starts a chat with its first question; the title is its first line. Or with "about" one about a prompt.
func (s *Server) handleChatNew(w http.ResponseWriter, r *http.Request) {
	if id := formID(r, "about"); id != 0 {
		s.chatAboutPrompt(w, r, store.PartID(id))
		return
	}
	text, err := chatText(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c, err := s.st.CreateChat(firstWords(ai.Title(text), 60), ai.MateOf(s.instrDir, r.PostFormValue("personality")).ID)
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
	if model := r.PostFormValue("model"); model != "" { // go on with another one
		if err := s.setChatModel(model); err != nil {
			fail(w, err)
			return
		}
		trigger2(w, "mig:chatllm")
	}
	if err := s.askChat(id); err != nil {
		serverError(w, err)
		return
	}
	s.chatPart("chatlog")(w, r)
}

func (s *Server) handleChatPin(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	if err := s.st.PinChat(id, r.PostFormValue("on") == "1"); err != nil {
		fail(w, err)
		return
	}
	s.hub.notify(event{Topic: evAI, Data: "{}"}) // the list
	w.WriteHeader(http.StatusNoContent)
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

// block is a text in a code block, a song with its label, for "New prompt from this".
func (a chatAbout) block(text string) string {
	s := fenced(text)
	if a.Prompt.Music() {
		ticks := s[:strings.IndexByte(s, '\n')]
		return ticks + "song" + s[len(ticks):]
	}
	return s
}

// opening is how a mate begins a chat about a prompt: said at once, not by the model, which reads
// it as its own words. An empty prompt has no block.
func (a chatAbout) opening(voice string) string {
	var b strings.Builder
	if voice == ai.Bloke {
		b.WriteString("Righto, let's have a look at this one.")
	} else {
		b.WriteString("Let's have a look at this one.")
	}
	if a.Text != "" {
		if a.Prompt.Music() {
			b.WriteString(" Your song:\n\n" + a.block(a.Text))
		} else {
			b.WriteString(" Your prompt:\n\n" + a.block(a.Text))
		}
	}
	if a.Answer.Text != "" {
		if q := strings.TrimSpace(a.Answer.Meta.Request); q != "" {
			b.WriteString("\n\nYou asked for this:\n\n> " + strings.ReplaceAll(q, "\n", "\n> "))
		}
		b.WriteString("\n\nAnd the AI came up with:\n\n" + a.block(a.Answer.Text))
	}
	if a.Begins {
		b.WriteString("\n\nThe video begins with your picture, which shows the looks and the place already. So the text needs only who moves, what happens, the camera and the sound.")
	}
	b.WriteString("\n\nWhat do you want to change then?")
	return b.String()
}

// handleAIDiscuss goes from a prompt to the cards of a new chat, which is to be about it. An answer that waits stays.
func (s *Server) handleAIDiscuss(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if text := formText(r); r.PostForm.Has("text") { // the page goes away
		if _, err := s.st.SaveDraft(id, text); err != nil {
			fail(w, err)
			return
		}
	}
	if _, err := s.talkAbout(id); err != nil {
		fail(w, err)
		return
	}
	navigate(w, sel{Chats: true, About: id})
}

// chatAboutPrompt begins a chat about a prompt with the mate chosen.
func (s *Server) chatAboutPrompt(w http.ResponseWriter, r *http.Request, id store.PartID) {
	about, err := s.talkAbout(id)
	if err != nil {
		fail(w, err)
		return
	}
	voice := ai.MateOf(s.instrDir, r.PostFormValue("personality")).ID
	if about.Empty() { // by now
		navigate(w, sel{Chats: true, Voice: voice})
		return
	}
	c, err := s.st.CreateChat(cmp.Or(about.Prompt.Title, firstWords(ai.Title(cmp.Or(about.Text, about.Answer.Text)), 60)), voice)
	if err != nil {
		serverError(w, err)
		return
	}
	m, err := s.st.AddChatMessage(c.ID, store.RoleAssistant, about.opening(voice))
	if err == nil && about.Text != "" {
		err = s.st.ShowPrompt(m.ID, 0, about.Prompt.ID)
	}
	if err != nil {
		serverError(w, err)
		return
	}
	s.hub.notify(event{Topic: evAI, Data: "{}"}) // the list
	navigate(w, sel{Chats: true, Chat: c.ID})
}
