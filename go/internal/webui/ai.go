package webui

// The AI bar above the editor: Ask (write a prompt from an idea, or improve
// the text as asked) and Describe (an image of the prompt, or an uploaded
// file). Every answer is a proposal, shown as a diff, to accept or discard.
// The jobs run in the queue's chat lane, as those of the chats do.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// aiNote is the ai event's data: what became of an AI job.
type aiNote struct {
	Prompt int64  `json:"prompt"`
	Part   int64  `json:"part,omitempty"`
	Chat   int64  `json:"chat,omitempty"` // an answer of a chat
	Folder int64  `json:"folder,omitempty"`
	Error  string `json:"error,omitempty"`
}

func aiWhat(sp ai.Spec) string {
	switch sp.Task {
	case ai.Write:
		return "AI write: " + firstWords(ai.Title(sp.Request), 40)
	case ai.Improve:
		return "AI change: " + firstWords(ai.Title(sp.Request), 40)
	case ai.Describe:
		if sp.UploadName != "" {
			return "AI describe " + firstWords(sp.UploadName, 40)
		}
		return "AI describe image"
	case ai.Chat:
		return "AI chat"
	case ai.Album:
		return fmt.Sprintf("AI writes song %d of %d for an album", sp.Track, sp.Tracks)
	}
	return "AI"
}

// ---- the runner side

// runChat runs one chat job (runJob's chat branch).
func (r *runner) runChat(ctx, jctx context.Context, job store.Job, sp ai.Spec) {
	if sp.Task == ai.Chat {
		r.answerChat(ctx, jctx, job, sp)
		return
	}
	var text string
	var err error
	if sp.Task == ai.Album {
		text, err = r.writeSong(jctx, job.PromptID.Int64, sp)
	} else {
		text, err = r.chat(jctx, sp)
	}
	if ctx.Err() != nil {
		return // shutting down: queued again at the next start
	}
	r.mu.Lock()
	stopped := r.stopped
	r.mu.Unlock()
	note := aiNote{Prompt: job.PromptID.Int64, Part: sp.PartID}
	switch {
	case stopped:
		if ferr := r.s.st.StoppedJob(job.ID); ferr != nil {
			fmt.Fprintln(term, "sloppator: stop job:", ferr)
		}
	default:
		if sp.Task == ai.Album {
			if err == nil {
				err = r.s.deliverSong(job, sp, text)
			}
		} else if err == nil {
			note, err = r.s.deliverAI(job, sp, text)
		} else {
			r.s.failedAsk(job, sp, err)
		}
		if err != nil {
			fmt.Fprintf(term, "sloppator: job #%d: %v\n", job.ID, err)
			note.Prompt, note.Part, note.Error = job.PromptID.Int64, sp.PartID, err.Error()
		}
		if ferr := r.s.st.FinishJob(job.ID, err); ferr != nil {
			fmt.Fprintln(term, "sloppator: finish job:", ferr)
		}
	}
	if sp.Upload != "" {
		os.Remove(filepath.Join(r.s.uploadsDir(), sp.Upload))
	}
	r.mu.Lock()
	r.cur, r.stopCur, r.stopped = nil, nil, false
	r.mu.Unlock()
	b, _ := json.Marshal(note)
	r.s.hub.notify(event{Topic: evQueue}, event{Topic: evJob}, event{Topic: evAI, Data: string(b)})
	r.s.settle()
}

// answerChat runs a job of a chat: the answer becomes the chat's next message; a failure
// stays on the job, which the chat shows with Try again.
func (r *runner) answerChat(ctx, jctx context.Context, job store.Job, sp ai.Spec) {
	text, model, err := r.chatTurns(jctx, sp.ChatID)
	if ctx.Err() != nil {
		return // shutting down: queued again at the next start
	}
	r.mu.Lock()
	stopped := r.stopped
	r.mu.Unlock()
	note := aiNote{Chat: sp.ChatID}
	if stopped {
		if ferr := r.s.st.StoppedJob(job.ID); ferr != nil {
			fmt.Fprintln(term, "sloppator: stop job:", ferr)
		}
	} else {
		if err == nil {
			_, err = r.s.st.AddChatAnswer(sp.ChatID, text, model)
		}
		if err != nil {
			fmt.Fprintf(term, "sloppator: job #%d: %v\n", job.ID, err)
			note.Error = err.Error()
		}
		if ferr := r.s.st.FinishJob(job.ID, err); ferr != nil {
			fmt.Fprintln(term, "sloppator: finish job:", ferr)
		}
	}
	r.mu.Lock()
	r.cur, r.stopCur, r.stopped = nil, nil, false
	r.mu.Unlock()
	b, _ := json.Marshal(note)
	r.s.hub.notify(event{Topic: evQueue}, event{Topic: evJob}, event{Topic: evAI, Data: string(b)})
}

// chatTurns sends a chat as it is to the chat model, for its next answer, and tells which model that is.
func (r *runner) chatTurns(ctx context.Context, chatID int64) (text, model string, err error) {
	c := r.s.cfg().Chat
	if c.Model == "" {
		return "", "", errNoChatModel
	}
	if err := r.s.chatModelThere(ctx, c.Model); err != nil {
		return "", c.Model, err
	}
	chat, err := r.s.st.Chat(chatID)
	if err != nil {
		return "", c.Model, err
	}
	ms, err := r.s.st.ChatMessages(chatID)
	if err != nil {
		return "", c.Model, err
	}
	turns := make([]ai.Turn, len(ms))
	for i, m := range ms {
		turns[i] = ai.Turn{Role: m.Role, Text: m.Text}
	}
	model = c.Model
	onText := r.writing()
	err = r.fit(ctx, "Waiting for the image", func() (err error) {
		req := mlx.ChatRequest{Model: c.Model, Temperature: c.Temperature, EnableThinking: c.Thinking}
		mate := ai.MateOf(r.s.instrDir, chat.Personality)
		if mate.Raw() {
			model = c.Model + rawMark
			text, err = ai.RunChat(ctx, r.client, req, r.s.instrDir, mate, "", turns, onText)
			return err
		}
		var about string
		if mate.Support() {
			about = r.s.installed(ctx) + "\n"
		}
		about += r.s.chatAbout(ctx, c.Model)
		text, err = ai.RunChat(ctx, r.client, req, r.s.instrDir, mate, about, turns, onText)
		return err
	})
	return text, model, err
}

// rawMark is stored behind the model of an answer made without instructions (ai.Mate.Raw): the mate can change later.
const rawMark = " (raw)"

var errNoChatModel = errors.New("no chat model: choose one in Settings")

// notThere is in the error of a chat model that was deleted.
const notThere = "is not on the server any more"

// chatModelThere asks the server for its models before it is asked to answer: for one that it does not have mlx-serve
// says nothing, but answers with whichever is loaded. A server that gives no list is trusted.
func (s *Server) chatModelThere(ctx context.Context, model string) error {
	info, why, at := s.lastInfo()
	if why != "" || time.Since(at) > modelListAge || !info.Has(model) {
		info, why = s.askInfo(ctx)
	}
	if why != "" || len(info.Models) == 0 || info.Has(model) {
		return nil
	}
	return fmt.Errorf("the chat model %s %s: choose another one", model, notThere)
}

// chatAbout is the line about the chat model after its instructions. Which server it
// is comes from the last list of models; without one it is asked for, briefly.
func (s *Server) chatAbout(ctx context.Context, model string) string {
	info, _, at := s.lastInfo()
	if at.IsZero() {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		info, _ = s.mlx().Info(ctx)
	}
	m, _ := info.Find(model)
	return ai.About(model, m.OwnedBy, mlx.Place(s.cfg().Endpoint))
}

// slopWords say that the chat model is thinking, one picked for each job.
var slopWords = []string{
	"Sloppulating", "Slopantering", "Slopitating", "Slopsorbing", "Slopthesizing",
	"Slopercolating", "Slopfermenting", "Slopstirring", "Slopnosticating", "Slopsplaining",
	"Slopifying", "Slopimagining", "Slopbrewing", "Slopwrangling", "Slopinating",
	"Sloptimizing", "Slopologizing", "Slopcrastinating", "Slopdiving", "Slopsmithing",
}

// writing gives the running job a slop word as its stage, and returns what puts the answer
// so far into its progress.
func (r *runner) writing() func(text string) {
	word := slopWords[rand.IntN(len(slopWords))]
	r.mu.Lock()
	if r.cur != nil {
		r.cur.Stage = word
	}
	r.mu.Unlock()
	r.s.hub.notify(event{Topic: evJob})
	return func(text string) {
		r.mu.Lock()
		if r.cur == nil {
			r.mu.Unlock()
			return
		}
		r.cur.Partial = text
		if !r.stopped {
			r.cur.Stage = word // it may have waited for memory
		}
		emit := time.Since(r.lastEvent) >= jobGap
		if emit {
			r.lastEvent = time.Now()
		}
		r.mu.Unlock()
		if emit {
			r.s.hub.notify(event{Topic: evJob})
		}
	}
}

// chat sends the job to the chat model, streaming the answer into the
// running job's progress.
func (r *runner) chat(ctx context.Context, sp ai.Spec) (string, error) {
	if model := r.s.cfg().Chat.Model; model == "" {
		return "", errNoChatModel
	} else if err := r.s.chatModelThere(ctx, model); err != nil {
		return "", err
	}
	var imgs []string
	if sp.Edit && sp.Task != ai.Describe {
		ids := sp.Pictures
		if len(ids) == 0 && sp.SourceID != 0 {
			ids = []int64{sp.SourceID}
		}
		for _, id := range ids {
			x, err := r.s.st.Source(id)
			var data []byte
			if n := sp.Frames[id]; n != 0 {
				x.Use.Frame = n
			}
			if err == nil {
				data, err = os.ReadFile(filepath.Join(r.s.st.Dir, filepath.FromSlash(x.PNG())))
			}
			var img string
			if err == nil {
				img, err = ai.ImageDataURL(data)
			}
			if err != nil { // it can be worded without them, but not with some: the numbers would be wrong
				imgs = nil
				break
			}
			imgs = append(imgs, img)
		}
	} else if sp.Task == ai.Describe {
		var data []byte
		var err error
		if sp.Upload != "" {
			data, err = os.ReadFile(filepath.Join(r.s.uploadsDir(), sp.Upload))
		} else {
			var im store.Image
			if im, err = r.s.st.Image(sp.ImageID); err == nil {
				data, err = os.ReadFile(filepath.Join(r.s.st.Dir, filepath.FromSlash(im.PNG())))
			}
		}
		var img string
		if err == nil {
			img, err = ai.ImageDataURL(data)
		}
		if err != nil {
			return "", fmt.Errorf("the image to describe: %w", err)
		}
		imgs = []string{img}
	}
	onText := r.writing()
	var text string
	err := r.fit(ctx, "Waiting for the image", func() (err error) {
		c := r.s.cfg().Chat
		req := mlx.ChatRequest{Model: c.Model, Temperature: c.Temperature, EnableThinking: c.Thinking}
		text, err = ai.Run(ctx, r.client, req, r.s.instrDir, sp, imgs, onText)
		if sp.Edit && len(imgs) > 0 && errors.Is(err, mlx.ErrBlind) { // known only now
			text, err = ai.Run(ctx, r.client, req, r.s.instrDir, sp, nil, onText)
		}
		return err
	})
	return text, err
}

// deliverAI stores an answer as the prompt's proposal: the AI bar shows it
// against the editor text, Accept makes it the next revision.
func (s *Server) deliverAI(job store.Job, sp ai.Spec, text string) (aiNote, error) {
	promptID := job.PromptID.Int64
	note := aiNote{Prompt: promptID, Part: sp.PartID}
	p, err := s.askingPart(promptID, sp)
	if err != nil {
		return note, err
	}
	note.Part = int64(p.Part)
	note.Folder = p.FolderID
	meta := store.ProposalMeta{Task: sp.Task, Request: sp.Request, BaseText: sp.BaseText, ImageID: sp.ImageID}
	if sp.Task == ai.Describe {
		meta.Source = describedFrom(s.st, sp)
	}
	if old, err := s.st.GetProposal(p.Part); err == nil { // asked in two windows
		s.askOutcome(old, store.AskDiscarded)
	}
	a := s.askOf(job, sp)
	a.Answer, a.Outcome = text, store.AskWaiting
	if meta.AskID, err = s.st.AddAsk(a); err != nil {
		return note, err
	}
	return note, s.st.SetProposal(p.Part, text, meta)
}

// askingPart is the prompt with the part that a job of Ask AI is for.
func (s *Server) askingPart(promptID int64, sp ai.Spec) (store.Prompt, error) {
	if sp.PartID == 0 {
		return s.st.Prompt(promptID)
	}
	return s.st.PromptOfPart(store.PartID(sp.PartID))
}

// blankPrompt tells whether a prompt is new: no revision, no draft text
// and no images. Only such a prompt takes an image file to describe.
func (s *Server) blankPrompt(p store.Prompt) (bool, error) {
	if strings.TrimSpace(p.DraftText.String) != "" {
		return false, nil
	}
	if _, err := s.st.LatestRevision(p.Part); err == nil {
		return false, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if all, err := s.st.Sources(p.Part); err != nil || len(all) > 0 {
		return false, err
	}
	ims, err := s.st.Images(p.ID)
	return len(ims) == 0, err
}

// editSource lets the AI see the images that the next edit is made from.
func (s *Server) editSource(sp *ai.Spec, part store.PartID) error {
	all, err := s.st.Sources(part)
	for _, x := range all.Pictures() {
		if !x.Empty() {
			sp.Pictures = append(sp.Pictures, x.ID)
			if x.Video() {
				if sp.Frames == nil {
					sp.Frames = map[int64]int{}
				}
				sp.Frames[x.ID] = x.Use.Frame
			}
		}
	}
	return err
}

func describedFrom(st *store.Store, sp ai.Spec) string {
	if sp.Upload != "" {
		return "upload " + sp.UploadName
	}
	if im, err := st.Image(sp.ImageID); err == nil {
		return "image " + im.UUID
	}
	return fmt.Sprintf("image #%d", sp.ImageID)
}

// ---- the AI bar

// aiView is what the AI bar shows: the job working on it, the pending
// proposal, or the Ask form.
type aiView struct {
	Job      *jobItem // a waiting or running chat job of this prompt
	Proposal *store.Proposal
	Diff     template.HTML
	Changed  bool // the text is not the one it was asked about any more
	ImageID  int64
	Blank    bool // a new prompt: an image file can be described into it
	First    bool // an edit without an instruction yet: Request edit with only the Ask field filled asks (editor.js)
	Error    string
	Same     bool   // the answer is the text asked about: nothing to accept
	Title    string // what was asked, in one line
	Menu     aiMenu
}

// aiMenu is the ⋮ menu beside the Ask field: ready-made requests, describe.
type aiMenu struct {
	Builtin, Own []ai.Ready
	OOB          bool
}

// aiMenu reads the own requests each time, so edits of the file apply at
// once. A file broken by hand shows none; the dialog tells why.
func (s *Server) aiMenu(p store.Prompt) aiMenu {
	var m aiMenu
	fitting := func(md string) []ai.Ready {
		all, _ := ai.ParseRequests(md)
		if p.Edits() {
			return all.Edits
		}
		if p.Music() {
			return all.Songs
		}
		return all.Prompts
	}
	if !s.cfg().HideBuiltin {
		m.Builtin = fitting(ai.BuiltinRequests())
	}
	if own, err := ai.OwnRequests(s.instrDir); err == nil {
		m.Own = fitting(own)
	}
	return m
}

// requestsForm edits the user's own requests: on a page of Settings, or in a
// dialog over a prompt, where the Ask field may hold something typed.
type requestsForm struct {
	Text, Builtin, Error string
	ShowBuiltin          bool // in the menu
	Unreadable           bool // never an empty field to save over them
}

func (s *Server) requestsForm() requestsForm {
	own, err := ai.OwnRequests(s.instrDir)
	d := requestsForm{Text: own, Builtin: ai.BuiltinRequests(), ShowBuiltin: !s.cfg().HideBuiltin, Unreadable: err != nil}
	if err == nil {
		_, err = ai.ParseRequests(own)
	}
	if err != nil {
		d.Error = capitalize(err.Error()) + "."
	}
	return d
}

func (s *Server) handleRequestsSave(w http.ResponseWriter, r *http.Request) {
	d := requestsForm{Text: formText(r), Builtin: ai.BuiltinRequests()}
	err := ai.SaveOwnRequests(s.instrDir, d.Text)
	if err != nil {
		d.Error = capitalize(err.Error()) + "."
	} else {
		say(w, "Saved.")
	}
	v := s.baseView(r)
	v.Set = &settingsView{Requests: d}
	s.render(w, http.StatusOK, "setreqsaved", v)
}

func (s *Server) aiView(v *view) error {
	if v.Prompt == nil {
		return nil
	}
	a := &aiView{Menu: s.aiMenu(*v.Prompt)}
	if v.Image != nil && !v.Prompt.Edits() && !v.Prompt.Music() {
		a.ImageID = v.Image.ID
	}
	blank, err := s.blankPrompt(*v.Prompt)
	if err != nil {
		return err
	}
	a.Blank = blank && !v.Prompt.Music()
	if v.Prompt.Edits() { // it has an image, but no instruction yet
		_, err := s.st.LatestRevision(v.Prompt.Part)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		all, serr := s.st.Sources(v.Prompt.Part)
		if serr != nil {
			return serr
		}
		a.First = err != nil && len(all) > 0
	}
	jobs, err := s.st.PromptJobs(v.Prompt.ID)
	if err != nil {
		return err
	}
	var chat []store.Job
	for _, j := range jobs {
		if j.Lane == store.LaneChat && (j.State == store.JobQueued || j.State == store.JobRunning) {
			var sp ai.Spec
			if _ = json.Unmarshal(j.Params, &sp); sp.PartID == 0 || sp.PartID == int64(v.Prompt.Part) {
				chat = append(chat, j)
			}
		}
	}
	if len(chat) > 0 {
		it := s.jobItems(chat[:1])[0]
		if run := s.runningItem(s.chatRunner); run != nil && run.ID == it.ID {
			it = *run
		}
		a.Job = &it
		if a.Title = firstWords(ai.Title(it.AI.Request), 80); it.AI.Request == "" {
			a.Title = it.What()
		}
	}
	if p, err := s.st.GetProposal(v.Prompt.Part); err == nil {
		a.Proposal, a.Title = &p, firstWords(ai.Title(p.Meta.Request), 80)
		// Clean trims the answer, so that is no change of the model's.
		a.Same = strings.TrimSpace(p.Text) == strings.TrimSpace(p.Meta.BaseText)
		// Against the text as it is now, also when that changed since.
		text := v.Prompt.DraftText.String
		if !v.Prompt.DraftText.Valid {
			if lv, err := s.st.LatestRevision(v.Prompt.Part); err == nil {
				text = lv.Text
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		a.Changed = text != p.Meta.BaseText
		// Only line breaks or spaces changed: mark them, or it looks like nothing.
		a.Diff = diffHTML(text, p.Text, strings.TrimSpace(text) != strings.TrimSpace(p.Text) && sameWords(text, p.Text))
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	v.AI = a
	return nil
}

// aiSection renders the AI bar alone: it refreshes on every job event, so
// it loads only what it shows.
func (s *Server) aiSection(w http.ResponseWriter, r *http.Request) {
	s.renderAI(w, r, "")
}

// aiBarView loads what the AI bar needs of the selection.
func (s *Server) aiBarView(r *http.Request) (view, error) {
	v := s.baseView(r)
	if v.Sel.Prompt != 0 {
		p, err := s.selected(&v.Sel)
		if err != nil {
			return v, err
		}
		v.Prompt = &p
		if v.Sel.Image != 0 {
			if im, err := s.st.Image(v.Sel.Image); err == nil && im.PromptID == p.ID {
				v.Image = &im
			}
		}
		if v.Image == nil {
			if ims, err := s.st.Images(p.ID); err == nil {
				v.Image = s.newest(p, ims, v.Sel.Parts == partsStars)
			}
		}
	}
	return v, s.aiView(&v)
}

func (s *Server) renderAI(w http.ResponseWriter, r *http.Request, errMsg string) {
	v, err := s.aiBarView(r)
	if err != nil {
		fail(w, err)
		return
	}
	if v.AI != nil {
		v.AI.Error = errMsg
	}
	s.render(w, http.StatusOK, "aibar", v)
}

func (s *Server) enqueueAI(p store.Prompt, sp ai.Spec) error {
	sp.PartID = int64(p.Part)
	if err := sp.Valid(); err != nil {
		return err
	}
	if _, err := s.st.Enqueue(store.LaneChat, []store.NewJob{{PromptID: p.ID, Params: sp}}); err != nil {
		return err
	}
	s.poke()
	s.hub.notify(event{Topic: evQueue})
	return nil
}

// songFamily is that of the model selected for a music prompt, as some want the style in a form of their own.
func (s *Server) songFamily(p store.Prompt) string {
	if !p.Music() {
		return ""
	}
	name, err := s.effectivePreset(p)
	if err != nil {
		return ""
	}
	return s.cfg().Presets[name].WorksLike()
}

// handleAIAsk: with text in the editor the AI changes it as asked; with
// none it writes a prompt from the idea typed.
func (s *Server) handleAIAsk(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.PromptOfPart(id)
	if err != nil {
		fail(w, err)
		return
	}
	text := formText(r)
	sp := ai.Spec{Task: ai.Improve, Request: strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("request"), "\r\n", "\n")), BaseText: text}
	if strings.TrimSpace(text) == "" {
		sp.Task = ai.Write
	}
	sp.Song, sp.Family = p.Music(), s.songFamily(p)
	if p.Edits() {
		sp.Edit = true
		if err := s.editSource(&sp, id); err != nil {
			fail(w, err)
			return
		}
	}
	if err := s.enqueueAI(p, sp); err != nil {
		s.renderAI(w, r, capitalize(err.Error())+".")
		return
	}
	s.renderAI(w, r, "")
}

// handleAIDescribe describes an uploaded file (multipart "file") or else
// the image shown (?image=, else the prompt's newest).
func (s *Server) handleAIDescribe(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.PromptOfPart(id)
	if err != nil {
		fail(w, err)
		return
	}
	if p.Music() {
		http.Error(w, "A song cannot be made from an image.", http.StatusBadRequest)
		return
	}
	if p.Edits() {
		http.Error(w, "This prompt says what to change, not what is seen: describe the image in another one.", http.StatusBadRequest)
		return
	}
	data, name, err := uploaded(w, r) // before the text: it limits what is read
	if err != nil {
		fail(w, err)
		return
	}
	sp := ai.Spec{Task: ai.Describe, BaseText: formText(r)}
	if data != nil {
		if blank, err := s.blankPrompt(p); err != nil {
			serverError(w, err)
			return
		} else if !blank {
			http.Error(w, "Describe an image file in a new, empty prompt.", http.StatusBadRequest)
			return
		}
		if err := os.MkdirAll(s.uploadsDir(), 0o700); err != nil {
			serverError(w, err)
			return
		}
		sp.Upload = uuid.NewString()
		sp.UploadName = name
		if err := os.WriteFile(filepath.Join(s.uploadsDir(), sp.Upload), data, 0o600); err != nil {
			serverError(w, err)
			return
		}
	} else {
		sel := parseSel(r.URL.Query())
		if sel.Image != 0 {
			if im, err := s.st.Image(sel.Image); err == nil && im.PromptID == p.ID {
				sp.ImageID = im.ID
			}
		}
		if sp.ImageID == 0 {
			if ims, err := s.st.Images(p.ID); err == nil {
				if im := s.newest(p, ims, sel.Parts == partsStars); im != nil {
					sp.ImageID = im.ID
				}
			}
		}
		if sp.ImageID == 0 {
			http.Error(w, "No image to describe.", http.StatusBadRequest)
			return
		}
	}
	if err := s.enqueueAI(p, sp); err != nil {
		if sp.Upload != "" {
			os.Remove(filepath.Join(s.uploadsDir(), sp.Upload))
		}
		fail(w, err)
		return
	}
	s.renderAI(w, r, "")
}

// handleAIAccept makes the proposal the prompt's new revision and puts it into
// the editor (an undoable edit). Edits not saved yet become a revision before
// it.
func (s *Server) handleAIAccept(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.st.GetProposal(id)
	if err != nil {
		fail(w, err)
		return
	}
	source, note := "ai", ai.Title(p.Meta.Request)
	if p.Meta.Task == ai.Describe {
		source, note = "describe", "described from "+p.Meta.Source
	}
	if err := s.st.AcceptProposal(id, formText(r), p.Text, source, note); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	v, err := s.fullView(r)
	if err != nil {
		serverError(w, err)
		return
	}
	v.OOB = true
	s.droppedAI(w, id, p, "Accepted.")
	w.Header().Set("HX-Trigger-After-Swap", headerJSON(map[string]any{"mig:settext": map[string]string{"text": p.Text, "part": id.String()}}))
	s.render(w, http.StatusOK, "aiaccepted", v)
}

func (s *Server) handleAIDiscard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.dropAI(w, id, store.AskDiscarded, "Answer discarded."); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	s.renderAI(w, r, "")
}

// dropAI takes the prompt's answer away, if there is one; outcome says why (store.Ask).
func (s *Server) dropAI(w http.ResponseWriter, id store.PartID, outcome, say string) error {
	p, err := s.st.GetProposal(id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err == nil {
		err = s.st.ClearProposal(id)
	}
	if err == nil {
		s.askOutcome(p, outcome)
		s.droppedAI(w, id, p, say)
	}
	return err
}

// droppedAI keeps an answer that went for the Undo of the notice, which ask.js shows.
func (s *Server) droppedAI(w http.ResponseWriter, id store.PartID, p store.Proposal, say string) {
	s.aiUndo.Store(id, p)
	triggerAlso(w, "mig:aidropped", map[string]any{"part": id, "say": say})
}

// handleAIRestore is that Undo.
func (s *Server) handleAIRestore(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := s.st.GetProposal(id); err == nil {
		http.Error(w, "There is a newer AI answer already.", http.StatusConflict)
		return
	}
	p, ok := s.aiUndo.LoadAndDelete(id)
	if !ok {
		http.Error(w, "Too late to undo.", http.StatusNotFound)
		return
	}
	if err := s.st.SetProposal(id, p.(store.Proposal).Text, p.(store.Proposal).Meta); err != nil {
		fail(w, err)
		return
	}
	s.askOutcome(p.(store.Proposal), store.AskWaiting)
	b, _ := json.Marshal(aiNote{Part: int64(id)})
	s.hub.notify(event{Topic: evAI, Data: string(b)})
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAIRetry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	old, err := s.st.GetProposal(id)
	if err != nil {
		fail(w, err)
		return
	}
	sp := ai.Spec{Task: old.Meta.Task, Request: old.Meta.Request, BaseText: old.Meta.BaseText, ImageID: old.Meta.ImageID}
	if sp.Task == ai.Describe && sp.ImageID == 0 {
		http.Error(w, "The uploaded image is gone: drop it onto the AI bar again.", http.StatusBadRequest)
		return
	}
	p, err := s.st.PromptOfPart(id)
	if err != nil {
		fail(w, err)
		return
	}
	sp.Edit, sp.Song, sp.Family = p.Edits(), p.Music(), s.songFamily(p)
	if sp.Edit {
		if err := s.editSource(&sp, id); err != nil {
			fail(w, err)
			return
		}
	}
	if err := s.enqueueAI(p, sp); err != nil {
		fail(w, err)
		return
	}
	if err := s.st.ClearProposal(id); err != nil {
		serverError(w, err)
		return
	}
	s.askOutcome(old, store.AskRetried)
	s.settle()
	s.renderAI(w, r, "")
}
