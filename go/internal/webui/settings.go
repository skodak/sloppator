package webui

// Settings: the mlx-serve address, the chat model and the image models
// ("configs" in config.json), each a page beside the list of them all.
// Everything offered comes from the server's own list of models; every change
// is written to config.json at once.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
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

const maxLoRAs = 8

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
	setModel    = "model" // one image model, named by ?model=
	setAbout    = "about" // version and licenses
)

var setPages = []string{setServer, setRequests, setGeneral, setModel, setAbout}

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
	Others       []serverModel // neither for images nor for chat
	LoRAs        []serverLoRA  // what the server names (mpd-llm), with who uses it
	Named        bool          // the server lists LoRAs
	Presets      []presetRow
	Model        modelForm // of the page setModel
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
func (s *Server) askInfo(r *http.Request) (mlx.Info, string) {
	c, l := s.cfg(), &s.models
	info, why := s.serverInfo(r)
	if r.Context().Err() != nil { // the browser went away: that says nothing
		return info, why
	}
	l.Lock()
	defer l.Unlock()
	l.endpoint, l.key, l.at, l.info, l.why = c.Endpoint, c.APIKey, time.Now(), info, why
	return info, why
}

// serverInfo asks mlx-serve for its models; why says in words what failed.
func (s *Server) serverInfo(r *http.Request) (info mlx.Info, why string) {
	ctx, cancel := context.WithTimeout(r.Context(), setup.Timeout)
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

// modelOptions lists models with the current one selected, also when the
// server does not have it.
func modelOptions(models []mlx.Model, current string, online bool) []modelOption {
	var out []modelOption
	found := false
	for _, m := range models {
		found = found || m.ID == current
		label := gib(m)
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
	for _, m := range info.Of(mlx.KindImage) {
		sm := serverModel{ID: m.ID, Label: gib(m)}
		for _, name := range usedBy(c, m.ID) {
			sm.Used = append(sm.Used, usedLink{name, sel{Settings: setModel, Model: name}.Query()})
		}
		d.Images = append(d.Images, sm)
	}
	for _, m := range info.Models {
		d.ChatBlind = d.ChatBlind || m.ID == c.Chat.Model && m.Blind()
		if m.Kind == mlx.KindOther {
			d.Others = append(d.Others, serverModel{ID: m.ID, Label: gib(m), Types: strings.Join(m.Types, ", ")})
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
			sl.Used = append(sl.Used, usedLink{name, sel{Settings: setModel, Model: name}.Query()})
		}
		d.LoRAs = append(d.LoRAs, sl)
	}
	if v.Sel.Settings == setModel {
		if p, err := c.Preset(v.Sel.Model); err == nil && v.Sel.Model != "" {
			d.Model = formOf(p)
			d.Model.Old, d.Model.Name = v.Sel.Model, v.Sel.Model
			d.Model.fill(c, info, why == "" && d.Known)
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
		d.Undoable = s.undo.count() + s.arcUndo.count()
	}
	def := c.DefaultName()
	for name, p := range c.Configs {
		d.Presets = append(d.Presets, presetRow{Name: name, Model: p.Model, Color: p.Color, LoRAs: len(p.LoRAs), Default: name == def, Missing: d.Known && why == "" && !info.Has(p.Model),
			URL: sel{Settings: setModel, Model: name}.Query()})
	}
	sort.Slice(d.Presets, func(i, j int) bool {
		return strings.ToLower(d.Presets[i].Name) < strings.ToLower(d.Presets[j].Name)
	})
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

// firstModels asks the server. While there is no image model, and the server has
// some, the first choice is made without any question.
func (s *Server) firstModels(r *http.Request) (note, problem string) {
	info, why := s.askInfo(r)
	if why != "" || len(s.cfg().Configs) > 0 {
		return "", ""
	}
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) { return setup.Fill(c, info) })
	switch {
	case err == nil:
		note = "Ready. The image models in the list were chosen from what mlx-serve has; change them now or later."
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
			if key != "" || n.Endpoint != to || r.PostFormValue("forget") == "1" {
				n.APIKey = key
			}
			n.Endpoint = to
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
			if _, err := n.Preset(name); err != nil {
				return err
			}
			n.Default = name
			return nil
		})
	}); err != nil {
		problem = capitalize(err.Error()) + "."
	} else {
		say(w, "This is the default now.")
	}
	s.showSettings(w, r, sel{Settings: setModel, Model: name}, "", problem)
}

// ---- one image model

type loraRow struct{ Path, Scale string }

// modelForm is an image model as typed.
type modelForm struct {
	Old                       string // its name before; "" = a new one
	Name, Model               string
	Models                    []modelOption
	Steps, Guidance, Negative string
	Color                     string
	LoRAs                     []loraRow
	Suggest                   []loraOption // what the server names
	Default                   bool
	Error                     string
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func formOf(p config.Preset) modelForm {
	d := modelForm{Model: p.Model, Negative: p.NegativePrompt, Color: p.Color}
	if p.Steps > 0 {
		d.Steps = strconv.Itoa(p.Steps)
	}
	if p.GuidanceScale != nil {
		d.Guidance = num(*p.GuidanceScale)
	}
	for _, l := range p.LoRAs {
		d.LoRAs = append(d.LoRAs, loraRow{l.Path, num(l.Scale)})
	}
	return d
}

func (d *modelForm) fill(c *config.Config, info mlx.Info, online bool) {
	d.Models = modelOptions(info.Of(mlx.KindImage), d.Model, online)
	d.Default = d.Old != "" && d.Old == c.DefaultName()
	d.Suggest = loraOptions(info.LoRAs, d.Model)
}

// loraOption is a LoRA the server names, as suggested for a field, with what it
// tells about it.
type loraOption struct {
	ID       string
	Scale    string // recommended strength; "" = not said
	Hint     string // its range and trigger words, in words
	Fit      string // "yes", "no" or "" for not known
	Triggers string
}

func optionOf(l mlx.LoRA, model string) loraOption {
	o := loraOption{ID: l.ID, Triggers: strings.Join(l.Triggers, ", ")}
	if l.Scale != nil {
		o.Scale = num(*l.Scale)
	}
	var hint []string
	if r := l.Range; r != nil {
		hint = append(hint, "works from "+num(r[0])+" to "+num(r[1]))
	}
	if o.Triggers != "" {
		hint = append(hint, "trigger words: "+o.Triggers)
	}
	o.Hint = strings.Join(hint, "; ")
	if model != "" {
		if fits, ok := l.Fits(model); ok && fits {
			o.Fit = "yes"
		} else if ok {
			o.Fit = "no"
		}
	}
	return o
}

// loraOptions are the LoRAs for the fields of an image model: those that fit it
// first, then those not known to, then the others; by name within each.
func loraOptions(ls []mlx.LoRA, model string) []loraOption {
	var out []loraOption
	for _, fit := range []string{"yes", "", "no"} {
		for _, l := range ls {
			if o := optionOf(l, model); o.Fit == fit {
				out = append(out, o)
			}
		}
	}
	return out
}

// serverLoRA is a LoRA of the server's list on its page.
type serverLoRA struct {
	loraOption
	For  string     // the models it fits, in words
	Used []usedLink // the image models that use it
}

// loraUsedBy names the image models that use a LoRA.
func loraUsedBy(c *config.Config, id string) []string {
	var names []string
	for name, p := range c.Configs {
		if slices.ContainsFunc(p.LoRAs, func(l config.LoRA) bool { return l.Path == id }) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// advance puts in what the settings beside Generate change.
func (d *modelForm) advance(q url.Values) {
	for k, to := range map[string]*string{"steps": &d.Steps, "guidance": &d.Guidance, "negative": &d.Negative} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			*to = v
		}
	}
	for i, path := range q["lora"] {
		for j := range d.LoRAs {
			if d.LoRAs[j].Path == path && i < len(q["scale"]) && strings.TrimSpace(q["scale"][i]) != "" {
				d.LoRAs[j].Scale = q["scale"][i]
			}
		}
	}
}

// ---- a new one: "+ Use" beside a model of the server, or a copy under a new name

type serverModel struct {
	ID, Label string
	Types     string     // what else it is for
	Used      []usedLink // the image models that use it
}

type usedLink struct {
	Name string
	URL  template.URL
}

// newModelDialog asks for the name of a copy, or of one more for a model in use.
type newModelDialog struct {
	Model, Copy string
	Name        string
	Carry       []struct{ Key, Value string } // the settings beside Generate, to be sent along
	Error       string
}

func (s *Server) handleModelNewDialog(w http.ResponseWriter, r *http.Request) {
	s.renderModelNew(w, r, newModelDialog{Copy: r.URL.Query().Get("copy")}, r.URL.Query())
}

func (s *Server) renderModelNew(w http.ResponseWriter, r *http.Request, d newModelDialog, q url.Values) {
	c := s.cfg()
	switch {
	case d.Copy != "":
		if _, err := c.Preset(d.Copy); err != nil {
			fail(w, err)
			return
		}
		if d.Name == "" {
			d.Name = setup.Name(d.Copy+" copy", c.Configs)
		}
		for _, k := range []string{"size", "custom", "steps", "guidance", "negative", "lora", "scale"} {
			for _, v := range q[k] {
				d.Carry = append(d.Carry, struct{ Key, Value string }{k, strings.TrimSpace(v)})
			}
		}
	case d.Model != "":
		if d.Name == "" {
			d.Name = setup.Name(d.Model, c.Configs)
		}
	default:
		fail(w, errors.New("which model?"))
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "modelnewdialog", v)
}

func usedBy(c *config.Config, model string) []string {
	var names []string
	for name, p := range c.Configs {
		if p.Model == model {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// handleModelNew adds one and opens its page; from under the editor it only
// joins the list there. The name is asked only for a copy, or when the
// model is in use already.
func (s *Server) handleModelNew(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	c := s.cfg()
	d := newModelDialog{Model: strings.TrimSpace(r.PostForm.Get("model")), Copy: r.PostForm.Get("copy"), Name: strings.TrimSpace(r.PostForm.Get("name"))}
	f := modelForm{Model: d.Model}
	if d.Copy != "" {
		p, err := c.Preset(d.Copy)
		if err != nil {
			fail(w, err)
			return
		}
		f = formOf(p)
		f.advance(r.PostForm)
	} else if !r.PostForm.Has("name") && d.Model != "" {
		if len(usedBy(c, d.Model)) > 0 {
			s.renderModelNew(w, r, d, nil)
			return
		}
		d.Name = setup.Name(d.Model, c.Configs)
	}
	f.Name = d.Name
	p, err := f.preset()
	if err == nil {
		err = s.saveConfig(func(c *config.Config) (*config.Config, error) {
			return c.Update(func(n *config.Config) error { return putPreset(n, "", f.Name, p) })
		})
	}
	if err != nil {
		d.Error = capitalize(err.Error()) + "."
		s.renderModelNew(w, r, d, r.PostForm)
		return
	}
	v, err := s.fullView(r)
	if err != nil {
		serverError(w, err)
		return
	}
	if v.Prompt == nil {
		navigate(w, sel{Settings: setModel, Model: f.Name})
		return
	}
	if r.PostForm.Has("size") { // as it is chosen there
		v.setSize(r.PostForm.Get("size"), r.PostForm.Get("custom"))
	}
	v.RunOOB = true
	w.Header().Set("HX-Trigger-After-Settle", headerJSON(map[string]any{"mig:dlgclose": nil,
		"mig:toast": map[string]string{"text": "Saved as " + f.Name + ". Choose it in the list of models."}}))
	s.render(w, http.StatusOK, "runcfgadv", v)
}

func (s *Server) handleLoRARow(w http.ResponseWriter, r *http.Request) {
	v := s.baseView(r)
	v.Dialog = loraRow{Scale: "1"}
	s.render(w, http.StatusOK, "lorarow", v)
}

// number reads a decimal typed with a point or a comma.
func number(s string) (float64, error) {
	f, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
	if err != nil || f != f || f > 1000 || f < -1000 {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	return f, nil
}

func parseSteps(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 200 {
		return 0, errors.New("steps must be a number from 1 to 200, or empty")
	}
	return n, nil
}

func parseGuidance(s string) (*float64, error) {
	if s == "" {
		return nil, nil
	}
	g, err := number(s)
	if err != nil || g < 0 {
		return nil, errors.New("guidance must be a number, or empty")
	}
	return &g, nil
}

func parseTemperature(s string) (*float64, error) {
	if s == "" {
		return nil, nil
	}
	t, err := number(s)
	if err != nil || t < 0 || t > 2 {
		return nil, errors.New("temperature must be a number from 0 to 2, or empty")
	}
	return &t, nil
}

// preset reads the form; rows without a path are dropped.
func (d modelForm) preset() (config.Preset, error) {
	p := config.Preset{Model: d.Model, NegativePrompt: d.Negative, Color: d.Color}
	if err := config.CheckName(d.Name); err != nil {
		return p, err
	}
	if d.Color != "" && !slices.Contains(config.Colors, d.Color) {
		return p, errors.New("unknown colour")
	}
	if d.Model == "" {
		return p, errors.New("choose a model")
	}
	var err error
	if p.Steps, err = parseSteps(d.Steps); err != nil {
		return p, err
	}
	if p.GuidanceScale, err = parseGuidance(d.Guidance); err != nil {
		return p, err
	}
	for _, l := range d.LoRAs {
		path, err := config.CleanLoRA(l.Path)
		if err != nil {
			return p, err
		}
		scale := 1.0
		if strings.TrimSpace(l.Scale) != "" {
			if scale, err = number(l.Scale); err != nil {
				return p, fmt.Errorf("strength of the LoRA: %w", err)
			}
		}
		p.LoRAs = append(p.LoRAs, config.LoRA{Path: path, Scale: scale})
	}
	if len(p.LoRAs) > maxLoRAs {
		return p, fmt.Errorf("at most %d LoRAs", maxLoRAs)
	}
	return p, nil
}

func (s *Server) handleModelSave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	f := func(k string) string { return strings.TrimSpace(r.PostForm.Get(k)) }
	d := modelForm{Old: r.PostForm.Get("old"), Name: f("name"), Model: f("model"), Steps: f("steps"), Guidance: f("guidance"), Negative: f("negative"), Color: f("color")}
	paths, scales := r.PostForm["lora"], r.PostForm["scale"]
	for i, p := range paths {
		if strings.TrimSpace(p) != "" && i < len(scales) {
			d.LoRAs = append(d.LoRAs, loraRow{p, scales[i]})
		}
	}
	p, err := d.preset()
	if err == nil && d.Old == "" {
		err = errors.New("which image model?")
	}
	if err == nil {
		// File first: a rename that fails after it leaves names without a
		// model, which the page shows, and nothing lost.
		err = s.saveConfig(func(c *config.Config) (*config.Config, error) {
			n, err := c.Update(func(n *config.Config) error { return putPreset(n, d.Old, d.Name, p) })
			if err == nil && d.Old != "" && d.Old != d.Name {
				err = s.st.RenameConfig(d.Old, d.Name)
			}
			return n, err
		})
	}
	if err != nil { // what was typed stays
		v := s.baseView(r)
		v.Sel = sel{Settings: setModel, Model: d.Old}
		s.settingsView(&v)
		v.Set.Checking = false
		if v.Sel.Settings == setModel {
			d.Error = capitalize(err.Error()) + "."
			info, why, at := s.lastInfo()
			d.fill(s.cfg(), info, why == "" && !at.IsZero())
			v.Set.Model = d
		} else {
			v.Set.Error = capitalize(err.Error()) + "."
		}
		v.OOB = true
		s.render(w, http.StatusOK, "setanswer", v)
		return
	}
	s.settle()
	at := sel{Settings: setModel, Model: d.Name}
	w.Header().Set("HX-Replace-Url", at.URL())
	say(w, "Saved.")
	s.showSettings(w, r, at, "", "")
}

// putPreset adds or replaces one, perhaps under a new name.
func putPreset(n *config.Config, old, name string, p config.Preset) error {
	if _, ok := n.Configs[old]; old != "" && !ok {
		return fmt.Errorf("%s is not there any more", old)
	}
	for other := range n.Configs {
		if other != old && strings.EqualFold(other, name) {
			return fmt.Errorf("there is a model named %s already", other)
		}
	}
	def := n.DefaultName()
	if len(n.Configs) == 0 {
		n.Configs, def = map[string]config.Preset{}, name
	}
	if old != "" && old == def {
		def = name
	}
	delete(n.Configs, old)
	n.Configs[name], n.Default = p, def
	return nil
}

type modelDeleteDialog struct {
	Name                     string
	Folders, Prompts, Queued int
	Error                    string
}

func (s *Server) handleModelDeleteDialog(w http.ResponseWriter, r *http.Request) {
	s.renderModelDelete(w, r, modelDeleteDialog{Name: r.URL.Query().Get("name")})
}

func (s *Server) renderModelDelete(w http.ResponseWriter, r *http.Request, d modelDeleteDialog) {
	var err error
	if d.Folders, d.Prompts, d.Queued, err = s.st.ConfigUse(d.Name); err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "modeldeletedialog", v)
}

func (s *Server) handleModelDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		if _, _, queued, err := s.st.ConfigUse(name); err != nil {
			return nil, err
		} else if queued > 0 {
			return nil, fmt.Errorf("images are waiting for %s: let them finish or cancel them first", name)
		}
		n, err := c.Update(func(n *config.Config) error {
			if name == n.DefaultName() {
				return errors.New("this is the default: make another one the default first")
			}
			n.Default = n.DefaultName()
			delete(n.Configs, name)
			return nil
		})
		if err != nil {
			return nil, err
		}
		return n, s.st.RenameConfig(name, "")
	})
	if err != nil {
		s.renderModelDelete(w, r, modelDeleteDialog{Name: name, Error: capitalize(err.Error()) + "."})
		return
	}
	s.settle()
	navigate(w, sel{Settings: setServer})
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
	v.Dialog = struct{ Finished, Asks, Backups, Undoable int }{finished, asks, len(copies), s.undo.count() + s.arcUndo.count()}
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
	s.undo.forget(s.st)
	s.arcUndo.forget(s.st)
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
