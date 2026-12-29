package webui

// Settings: the mlx-serve address, the chat model and the model presets
// ("presets" in config.json), each a page beside the list of them all.
// Everything offered comes from the server's own list of models; every change
// is written to config.json at once.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/setup"
	"github.com/skodak/sloppator/go/internal/store"
)

// modelOption is one model of the server in a list.
type modelOption struct {
	ID, Label string
	Selected  bool
}

// The pages of Settings, ?settings= in the URL.
const (
	setServer   = "server"   // mlx-serve, its models, the chat model
	setRequests = "requests" // the user's own AI requests
	setGeneral  = "general"
	setPreset   = "preset" // one model preset, named by ?preset=
	setAbout    = "about"  // version and licenses
)

var setPages = []string{setServer, setRequests, setGeneral, setPreset, setAbout}

// presetKinds are the lists of model presets in Settings, in their order.
var presetKinds = []struct{ media, title, short string }{
	{config.Image, "Image model presets", "Images"},
	{config.Video, "Video model presets", "Videos"},
	{config.Audio, "Sound model presets", "Sounds"},
	{config.Music, "Music model presets", "Music"},
	{config.Speech, "Speech model presets", "Speech"},
}

// presetList are the model presets for one kind of result.
type presetList struct {
	Title string
	Rows  []presetRow
}

type presetRow struct {
	Name, Model, Color string
	LoRAs              int
	Default, Missing   bool // Missing: the server does not have the model
	URL                template.URL
}

type settingsView struct {
	Endpoint     string
	HasKey       bool
	Found        int    // models on the server
	Offline      string // why there is no list
	NoImages     bool   // the server has no image model
	Known        bool   // the server was asked before
	Checking     bool   // the page is to ask it now
	Parts        bool   // the parts that follow the answer come on their own
	GetImage     string // what to download then
	GetChat      string
	Chat         string
	Chats        []modelOption
	ChatMissing  bool   // no chat model chosen
	Temperature  string // of the chat model; "" for the server's own
	Thinking     bool
	ChatBlind    bool          // the chat model cannot describe images
	Images       []serverModel // what the server has, with who uses it
	Videos       []serverModel // the same for video models
	Sounds       []serverModel // and those for sound effects
	Songs        []serverModel // and music
	Speakers     []serverModel // and speech
	Others       []serverModel // for nothing of these
	LoRAs        []serverLoRA  // what the server names (mpd-llm), with who uses it
	Named        bool          // the server lists LoRAs
	Presets      []presetList  // without the empty ones
	Preset       presetForm    // of the page setPreset
	Requests     requestsForm
	Asked        []store.Asked        // what Ask AI was asked, of the same page
	Asks         int                  // how many questions are kept, of the page setAbout
	License      string               // of the page setAbout
	Stash        string               // its folder, likewise
	Backups      []store.OldCopy      // its old copies, likewise
	Instructions []ai.InstructionFile // built in or the user's own, likewise
	Finished     int                  // finished jobs kept, likewise
	FreeSpace    int64                // free pages of the database, likewise
	Undoable     int                  // deleted images and archive items that Undo can bring back
	Sizes        sizesForm
	Note, Error  string
}

// modelList is the last answer of mlx-serve. Pages show it at once and never wait for
// a machine that may be off: where it is old, they ask again from the browser
// (handleSettingsCheck).
type modelList struct {
	sync.Mutex
	endpoint, key string
	at            time.Time // zero = never asked
	info          mlx.Info
	why           string
}

const modelListAge = 10 * time.Second

// lastInfo is the last answer from the current address; at is zero without one.
func (s *Server) lastInfo() (info mlx.Info, why string, at time.Time) {
	c, l := s.cfg(), &s.models
	l.Lock()
	defer l.Unlock()
	if l.endpoint != c.Endpoint || l.key != c.APIKey {
		return
	}
	return l.info, l.why, l.at
}

// askInfo asks and keeps the answer. It does not hold the lock meanwhile.
func (s *Server) askInfo(ctx context.Context) (mlx.Info, string) {
	c, l := s.cfg(), &s.models
	info, why := s.serverInfo(ctx)
	if ctx.Err() != nil { // the browser went away: that says nothing
		return info, why
	}
	l.Lock()
	defer l.Unlock()
	l.endpoint, l.key, l.at, l.info, l.why = c.Endpoint, c.APIKey, time.Now(), info, why
	return info, why
}

// serverInfo asks mlx-serve for its models; why says in words what failed.
func (s *Server) serverInfo(ctx context.Context) (info mlx.Info, why string) {
	ctx, cancel := context.WithTimeout(ctx, setup.Timeout)
	defer cancel()
	client := s.mlx()
	info, err := client.Info(ctx)
	if err == nil {
		// Models may have been downloaded since it started. If this fails, the first answer is still good.
		if added, err := client.Rescan(ctx); err == nil && added > 0 {
			if again, err := client.Info(ctx); err == nil {
				info = again
			}
		}
		// Only a proxy such as mpd-llm lists LoRAs; without the list nothing changes.
		if ls, err := client.LoRAs(ctx); err == nil {
			info.LoRAs, info.Named = ls, true
		}
	}
	var ue *url.Error
	switch {
	case err == nil:
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, context.DeadlineExceeded):
		why = "Nothing answers there. Is mlx-serve running?"
	case strings.HasPrefix(err.Error(), "401"), strings.HasPrefix(err.Error(), "403"):
		why = "mlx-serve wants an API key, or another one."
	case errors.As(err, &ue):
		why = "Cannot connect: " + ue.Err.Error() + "."
	default:
		why = capitalize(err.Error()) + "."
	}
	return info, why
}

// gib is a model's size, to judge what fits into memory.
func gib(m mlx.Model) string {
	if m.Bytes <= 0 {
		return m.ID
	}
	return fmt.Sprintf("%s (%.1f GB)", m.ID, float64(m.Bytes)/1e9)
}

// named is gib after the alias or the name for people, where there is one.
func named(m mlx.Model) string {
	if name := cmp.Or(m.Alias, setup.Label(m.ID)); name != "" {
		return name + ": " + gib(m)
	}
	return gib(m)
}

// modelOptions lists models with the current one selected, also when the
// server does not have it.
func modelOptions(models []mlx.Model, current string, online bool) []modelOption {
	var out []modelOption
	found := false
	for _, m := range models {
		found = found || m.ID == current
		label := named(m)
		if m.Kind == mlx.KindChat && m.Sees() {
			label += ", image-to-text"
		}
		out = append(out, modelOption{ID: m.ID, Label: label, Selected: m.ID == current})
	}
	if current != "" && !found {
		label := current
		if online {
			label += " (not on the server)"
		}
		out = append([]modelOption{{ID: current, Label: label, Selected: true}}, out...)
	}
	return out
}

// settingsView fills the list of pages and the page of v.Sel from the last answer of
// the server. Checking says that it has to be asked again.
func (s *Server) settingsView(v *view) {
	info, why, at := s.lastInfo()
	c := s.cfg()
	d := &settingsView{Endpoint: c.Endpoint, HasKey: c.APIKey != "", Found: len(info.Models), Offline: why,
		GetImage: setup.ImageModel, GetChat: setup.ChatModel,
		Chat: c.Chat.Model, Chats: modelOptions(info.Of(mlx.KindChat), c.Chat.Model, why == "" && !at.IsZero()), ChatMissing: c.Chat.Model == "", Thinking: c.Chat.Thinking}
	if t := c.Chat.Temperature; t != nil {
		d.Temperature = strconv.FormatFloat(*t, 'f', -1, 64)
	}
	d.Known = !at.IsZero()
	d.Checking = time.Since(at) > modelListAge || (why != "" && v.Sel.Settings == setServer)
	d.NoImages = d.Known && why == "" && len(info.Of(mlx.KindImage)) == 0
	served := func(m mlx.Model) serverModel {
		sm := serverModel{ID: m.ID, Name: setup.Label(m.ID), Label: gib(m)}
		for _, name := range usedBy(c, m.ID) {
			sm.Used = append(sm.Used, usedLink{name, sel{Settings: setPreset, Preset: name}.Query()})
		}
		return sm
	}
	for _, m := range info.Of(mlx.KindImage) {
		d.Images = append(d.Images, served(m))
	}
	for _, m := range info.Models {
		d.ChatBlind = d.ChatBlind || m.ID == c.Chat.Model && m.Blind()
		if m.Kind == mlx.KindVideo { // not Of: a model of no known kind is hardly one
			d.Videos = append(d.Videos, served(m))
		}
		if m.Kind == mlx.KindSound {
			d.Sounds = append(d.Sounds, served(m))
		}
		if m.Kind == mlx.KindMusic {
			d.Songs = append(d.Songs, served(m))
		}
		if m.Kind == mlx.KindSpeech {
			d.Speakers = append(d.Speakers, served(m))
		}
		if m.Kind == mlx.KindOther {
			d.Others = append(d.Others, serverModel{ID: m.ID, Name: setup.Label(m.ID), Label: gib(m), Types: strings.Join(m.Types, ", ")})
		}
	}
	d.Named = info.Named
	for _, l := range info.LoRAs {
		sl := serverLoRA{loraOption: optionOf(l, ""), For: "fits: not said"}
		if l.Models != nil {
			sl.For = "fits none of these models"
			if len(l.Models) > 0 {
				sl.For = "for " + strings.Join(l.Models, ", ")
			}
		}
		for _, name := range loraUsedBy(c, l.ID) {
			sl.Used = append(sl.Used, usedLink{name, sel{Settings: setPreset, Preset: name}.Query()})
		}
		d.LoRAs = append(d.LoRAs, sl)
	}
	if v.Sel.Settings == setPreset {
		if p, ok := c.Presets[v.Sel.Preset]; ok {
			d.Preset = formOf(p)
			d.Preset.Old, d.Preset.Name = v.Sel.Preset, v.Sel.Preset
			d.Preset.fill(c, info, why == "" && d.Known)
		} else { // renamed or deleted in another tab
			v.Sel = sel{Settings: setServer}
		}
	}
	d.Sizes.Text = sizeLines(c.SizeList())
	if v.Sel.Settings == setRequests {
		d.Requests = s.requestsForm()
		d.Asked, _ = s.st.AskedList(maxAsked)
	}
	if v.Sel.Settings == setAbout {
		b, _ := staticFS.ReadFile("static/LICENSE.txt")
		d.License, d.Stash = string(b), s.st.Dir
		d.Backups, _ = store.OldCopies(s.st.Dir)
		d.Instructions = ai.InstructionFiles(s.instrDir)
		d.Finished, _ = s.st.CountFinished()
		d.Asks, _ = s.st.CountAsks()
		d.FreeSpace, _ = s.st.FreeSpace()
		d.Undoable = s.undo.count() + s.arcUndo.count() + s.srcUndo.count()
	}
	for _, k := range presetKinds {
		l, def := presetList{Title: k.title}, c.DefaultName(k.media)
		for _, name := range c.PresetsFor(k.media) {
			p := c.Presets[name]
			l.Rows = append(l.Rows, presetRow{Name: name, Model: p.Model, Color: p.Color, LoRAs: len(p.LoRAs), Default: name == def, Missing: d.Known && why == "" && !info.Has(p.Model),
				URL: sel{Settings: setPreset, Preset: name}.Query()})
		}
		sort.SliceStable(l.Rows, func(i, j int) bool {
			return strings.ToLower(l.Rows[i].Name) < strings.ToLower(l.Rows[j].Name)
		})
		if len(l.Rows) > 0 {
			d.Presets = append(d.Presets, l)
		}
	}
	v.Set = d
}

// say shows a short message over the page, which it does not change.
func say(w http.ResponseWriter, text string) {
	trigger(w, "mig:toast", map[string]string{"text": text})
}

// showSettings answers a change made on the page at: that page and the list.
func (s *Server) showSettings(w http.ResponseWriter, r *http.Request, at sel, note, problem string) {
	v := s.baseView(r)
	v.Sel = at
	s.settingsView(&v)
	v.Set.Note, v.Set.Error, v.Set.Checking, v.OOB = note, problem, false, true
	s.render(w, http.StatusOK, "setanswer", v)
}

// showParts answers with what depends on the server: not the fields for its
// address, in which someone may be typing.
func (s *Server) showParts(w http.ResponseWriter, r *http.Request, note, problem string) {
	v := s.baseView(r)
	s.settingsView(&v)
	v.Set.Note, v.Set.Error, v.Set.Checking, v.Set.Parts, v.OOB = note, problem, false, true, true
	s.render(w, http.StatusOK, "setparts", v)
}

// handleModelsRaw shows what the saved server answers to GET /v1/models, the JSON
// indented: to see what a new version of mlx-serve tells. The saved address and key,
// never one only typed: a key goes only to its own server.
func (s *Server) handleModelsRaw(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), setup.Timeout)
	defer cancel()
	d := struct {
		URL, Status, Text, Error string
	}{URL: strings.TrimRight(s.cfg().Endpoint, "/") + "/v1/models"}
	status, body, err := s.mlx().RawModels(ctx)
	switch {
	case err != nil:
		d.Error = capitalize(err.Error()) + "."
	default:
		d.Status = strconv.Itoa(status) + " " + http.StatusText(status)
		var out bytes.Buffer
		if json.Indent(&out, body, "", "  ") == nil {
			d.Text = out.String()
		} else {
			d.Text = strings.ToValidUTF8(string(body), "�") // not JSON: as it came
		}
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "modelsraw", v)
}

// handleSettingsCheck is sent by a page with an old answer, or none.
func (s *Server) handleSettingsCheck(w http.ResponseWriter, r *http.Request) {
	note, problem := s.firstModels(r)
	s.showParts(w, r, note, problem)
}

// firstModels asks the server. While there is no model preset, and the server has
// some, the first choice is made without any question.
func (s *Server) firstModels(r *http.Request) (note, problem string) {
	info, why := s.askInfo(r.Context())
	if why != "" || len(s.cfg().PresetsFor(config.Image)) > 0 {
		return "", ""
	}
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) { return setup.Fill(c, info) })
	switch {
	case err == nil:
		note = "Ready. The model presets in the list were made from what mlx-serve has; change them now or later."
	case !errors.Is(err, setup.ErrNoModels): // the page says that one at length
		problem = capitalize(err.Error()) + "."
	}
	return note, problem
}

// handleSettingsServer saves the address and the API key. A key belongs to
// its server: another address does not get the old one.
func (s *Server) handleSettingsServer(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.PostFormValue("api_key"))
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		to, err := config.CleanEndpoint(r.PostFormValue("endpoint"))
		if err != nil {
			return nil, err
		}
		return c.Update(func(n *config.Config) error {
			if err := n.SetEndpoint(to); err != nil {
				return err
			}
			if key != "" || r.PostFormValue("forget") == "1" {
				return n.SetAPIKey(key)
			}
			return nil
		})
	})
	if err != nil {
		s.showSettings(w, r, sel{Settings: setServer}, "", capitalize(err.Error())+".")
		return
	}
	note, problem := s.firstModels(r)
	s.showSettings(w, r, sel{Settings: setServer}, note, problem)
}

func (s *Server) handleSettingsChat(w http.ResponseWriter, r *http.Request) {
	chat := config.Chat{Model: r.PostFormValue("model"), Thinking: r.PostFormValue("thinking") != ""}
	problem := ""
	temperature, err := parseTemperature(strings.TrimSpace(r.PostFormValue("temperature")))
	if err != nil { // the rest is right: save it
		chat.Temperature = s.cfg().Chat.Temperature
		problem = capitalize(err.Error()) + "."
	} else {
		chat.Temperature = temperature
	}
	if err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error { n.Chat = chat; return nil })
	}); err != nil {
		problem = capitalize(err.Error()) + "."
	}
	if problem == "" {
		say(w, "Saved.")
	}
	s.showParts(w, r, "", problem)
}

// handleSettingsShow saves a "Show …" box at once. It answers with nothing to
// swap: someone may be typing on the page.
func (s *Server) handleSettingsShow(set func(c *config.Config, show bool)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		show := r.PostFormValue("show") != ""
		if err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
			return c.Update(func(n *config.Config) error { set(n, show); return nil })
		}); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// sizesForm is the list of sizes as typed.
type sizesForm struct{ Text, Error string }

// sizeLines ends with a newline, so that the next size can be typed at once.
func sizeLines(sizes []string) string { return strings.Join(sizes, "\n") + "\n" }

func (s *Server) handleSettingsSizes(w http.ResponseWriter, r *http.Request) {
	d := sizesForm{Text: formText(r)}
	sizes, err := config.ParseSizes(d.Text)
	if err == nil {
		err = s.saveConfig(func(c *config.Config) (*config.Config, error) {
			return c.Update(func(n *config.Config) error { n.Sizes = sizes; return nil })
		})
	}
	if err != nil {
		d.Error = capitalize(err.Error()) + "."
	} else {
		d.Text = sizeLines(sizes)
		say(w, "Saved.")
	}
	v := s.baseView(r)
	v.Set = &settingsView{Sizes: d}
	s.render(w, http.StatusOK, "setsizes", v)
}

func (s *Server) handleSettingsDefault(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	problem := ""
	if err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		return c.Update(func(n *config.Config) error {
			p, ok := n.Presets[name]
			if !ok {
				return fmt.Errorf("%s is not there any more", name)
			}
			n.SetDefault(p.Makes(), name)
			return nil
		})
	}); err != nil {
		problem = capitalize(err.Error()) + "."
	} else {
		say(w, "This is the default now.")
	}
	s.showSettings(w, r, sel{Settings: setPreset, Preset: name}, "", problem)
}

// handlePurgeHistoryDialog asks before the kept history goes (About).
func (s *Server) handlePurgeHistoryDialog(w http.ResponseWriter, r *http.Request) {
	copies, err := store.OldCopies(s.st.Dir)
	if err != nil {
		serverError(w, err)
		return
	}
	finished, err := s.st.CountFinished()
	if err != nil {
		serverError(w, err)
		return
	}
	asks, err := s.st.CountAsks()
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = struct{ Finished, Asks, Backups, Undoable int }{finished, asks, len(copies), s.undo.count() + s.arcUndo.count() + s.srcUndo.count()}
	s.render(w, http.StatusOK, "purgehistory", v)
}

// handlePurgeHistory deletes the finished jobs, what the AI was asked, what Undo could bring
// back and the old copies of the database and the settings, and compacts the database.
func (s *Server) handlePurgeHistory(w http.ResponseWriter, r *http.Request) {
	if _, err := s.st.ClearFinished(); err != nil {
		serverError(w, err)
		return
	}
	if err := s.st.ClearAsks(); err != nil {
		serverError(w, err)
		return
	}
	s.hub.notify(event{Topic: evQueue})
	s.undo.forgetAll()
	s.arcUndo.forgetAll()
	s.srcUndo.forgetAll()
	s.mateUndo.forgetAll()
	s.draftUndo.forgetAll()
	if err := s.st.PurgeUndo(); err != nil {
		serverError(w, err)
		return
	}
	if _, err := store.PurgeOldCopies(s.st.Dir); err != nil {
		serverError(w, err)
		return
	}
	if err := s.st.Compact(); err != nil {
		serverError(w, err)
		return
	}
	navigate(w, sel{Settings: setAbout})
}
