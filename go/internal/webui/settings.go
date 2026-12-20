package webui

// Settings: the mlx-serve address, the chat model and the image models
// ("configs" in config.json). Everything offered comes from the server's own
// list of models; every change is written to config.json at once.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/setup"
)

const maxLoRAs = 8

// modelOption is one model of the server in a list.
type modelOption struct {
	ID, Label string
	Selected  bool
}

type presetRow struct {
	Name, Model      string
	LoRAs            int
	Default, Missing bool // Missing: the server does not have the model
}

type settingsDialog struct {
	Endpoint    string
	Forced      bool // by --endpoint
	HasKey      bool
	Found       int    // models on the server
	Offline     string // why there is no list
	NoImages    bool   // the server has no image model
	Small, Big  string // what to download then
	SmallChat   string
	Chats       []modelOption
	ChatMissing bool // no chat model chosen
	Presets     []presetRow
	Note, Error string
}

// serverInfo asks mlx-serve for its models; why says in words what failed.
func (s *Server) serverInfo(r *http.Request) (info mlx.Info, why string) {
	ctx, cancel := context.WithTimeout(r.Context(), setup.Timeout)
	defer cancel()
	info, err := s.mlx().Info(ctx)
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
		out = append(out, modelOption{ID: m.ID, Label: gib(m), Selected: m.ID == current})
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

// showSettings renders the dialog as things are now. After a change, the
// model list under the editor comes along.
func (s *Server) showSettings(w http.ResponseWriter, r *http.Request, changed bool, note, problem string) {
	info, why := s.serverInfo(r)
	s.renderSettings(w, r, info, why, changed, note, problem)
}

func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, info mlx.Info, why string, changed bool, note, problem string) {
	c := s.cfg()
	d := settingsDialog{Endpoint: c.Endpoint, Forced: c.EndpointForced(), HasKey: c.APIKey != "", Found: len(info.Models), Offline: why,
		Small: setup.SmallImage, Big: setup.BigImage, SmallChat: setup.SmallChat,
		Chats: modelOptions(info.Of(mlx.KindChat), c.Chat.Model, why == ""), ChatMissing: c.Chat.Model == "",
		Note: note, Error: problem}
	d.NoImages = why == "" && len(info.Of(mlx.KindImage)) == 0
	def := c.DefaultName()
	for name, p := range c.Configs {
		d.Presets = append(d.Presets, presetRow{Name: name, Model: p.Model, LoRAs: len(p.LoRAs), Default: name == def, Missing: why == "" && !info.Has(p.Model)})
	}
	sort.Slice(d.Presets, func(i, j int) bool { return d.Presets[i].Name < d.Presets[j].Name })
	v := s.baseView(r)
	if changed {
		full, err := s.fullView(r)
		if err != nil {
			serverError(w, err)
			return
		}
		v, v.RunOOB = full, full.Prompt != nil
	}
	v.Dialog = d
	s.render(w, http.StatusOK, "settingsdialog", v)
}

func (s *Server) handleSettingsDialog(w http.ResponseWriter, r *http.Request) {
	s.showSettings(w, r, false, "", "")
}

// handleSetup is sent by the page itself while there is no image model: with
// a server that has some, the first choice is made without any question.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) { s.fillSettings(w, r, "") }

// fillSettings shows the dialog, after choosing models if there are none.
func (s *Server) fillSettings(w http.ResponseWriter, r *http.Request, note string) {
	info, why := s.serverInfo(r)
	problem := ""
	if why == "" && len(s.cfg().Configs) == 0 {
		err := s.saveConfig(func(c *config.Config) (*config.Config, error) { return setup.Fill(c, info) })
		switch {
		case err == nil:
			note = "Ready. These models were chosen from what mlx-serve has; change them here, now or later."
		case !errors.Is(err, setup.ErrNoModels): // the dialog says that one at length
			problem = capitalize(err.Error()) + "."
		}
	}
	s.renderSettings(w, r, info, why, true, note, problem)
}

// handleSettingsServer saves the address and the API key. A key belongs to
// its server: another address does not get the old one.
func (s *Server) handleSettingsServer(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.PostFormValue("api_key"))
	err := s.saveConfig(func(c *config.Config) (*config.Config, error) {
		if c.EndpointForced() {
			return nil, errors.New("the address was given with --endpoint")
		}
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
		s.showSettings(w, r, false, "", capitalize(err.Error())+".")
		return
	}
	s.fillSettings(w, r, "")
}

// change runs one edit of config.json and shows the dialog again.
func (s *Server) change(w http.ResponseWriter, r *http.Request, note string, edit func(*config.Config) error) {
	if err := s.saveConfig(func(c *config.Config) (*config.Config, error) { return c.Update(edit) }); err != nil {
		s.showSettings(w, r, false, "", capitalize(err.Error())+".")
		return
	}
	s.showSettings(w, r, true, note, "")
}

func (s *Server) handleSettingsChat(w http.ResponseWriter, r *http.Request) {
	model := r.PostFormValue("model")
	s.change(w, r, "Saved.", func(n *config.Config) error { n.Chat.Model = model; return nil })
}

func (s *Server) handleSettingsDefault(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	s.change(w, r, "Saved.", func(n *config.Config) error {
		if _, err := n.Preset(name); err != nil {
			return err
		}
		n.Default = name
		return nil
	})
}

// ---- one image model

type loraRow struct{ Path, Scale string }

type modelDialog struct {
	Old                             string // its name before; "" = a new one
	Name, Model                     string
	Models                          []modelOption
	Size, Steps, Guidance, Negative string
	LoRAs                           []loraRow
	Offline                         string
	CanDelete                       bool
	Error                           string
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func (s *Server) handleModelDialog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c := s.cfg()
	d := modelDialog{Size: "1024x1024"}
	from := q.Get("name")
	if from == "" {
		from = q.Get("copy")
	}
	if from != "" {
		p, err := c.Preset(from)
		if err != nil {
			fail(w, err)
			return
		}
		d.Model, d.Size, d.Negative = p.Model, p.DefaultSize, p.NegativePrompt
		if p.Steps > 0 {
			d.Steps = strconv.Itoa(p.Steps)
		}
		if p.GuidanceScale != nil {
			d.Guidance = num(*p.GuidanceScale)
		}
		for _, l := range p.LoRAs {
			d.LoRAs = append(d.LoRAs, loraRow{l.Path, num(l.Scale)})
		}
	}
	if q.Get("copy") != "" { // with what "Advanced" changes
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
	d.Old = q.Get("name")
	if d.Name = d.Old; d.Old == "" && from != "" {
		d.Name = from + " copy"
	}
	s.renderModel(w, r, d)
}

func (s *Server) renderModel(w http.ResponseWriter, r *http.Request, d modelDialog) {
	info, why := s.serverInfo(r)
	d.Offline = why
	d.Models = modelOptions(info.Of(mlx.KindImage), d.Model, why == "")
	d.CanDelete = d.Old != "" && d.Old != s.cfg().DefaultName()
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "modeldialog", v)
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

// preset reads the form; rows without a path are dropped.
func (d modelDialog) preset() (config.Preset, error) {
	p := config.Preset{Model: d.Model, DefaultSize: d.Size, NegativePrompt: d.Negative}
	if err := config.CheckName(d.Name); err != nil {
		return p, err
	}
	if d.Model == "" {
		return p, errors.New("choose a model")
	}
	if d.Size != "" && !config.ValidSize(d.Size) {
		return p, fmt.Errorf("size %q: write it as WxH, e.g. 1024x1024", d.Size)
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
	d := modelDialog{Old: r.PostForm.Get("old"), Name: f("name"), Model: f("model"), Size: f("size"), Steps: f("steps"), Guidance: f("guidance"), Negative: f("negative")}
	paths, scales := r.PostForm["lora"], r.PostForm["scale"]
	for i, p := range paths {
		if strings.TrimSpace(p) != "" && i < len(scales) {
			d.LoRAs = append(d.LoRAs, loraRow{p, scales[i]})
		}
	}
	p, err := d.preset()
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
	if err != nil {
		d.Error = capitalize(err.Error()) + "."
		s.renderModel(w, r, d)
		return
	}
	s.settle()
	s.showSettings(w, r, true, "Saved "+d.Name+".", "")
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
}

func (s *Server) handleModelDeleteDialog(w http.ResponseWriter, r *http.Request) {
	d := modelDeleteDialog{Name: r.URL.Query().Get("name")}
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
		s.showSettings(w, r, false, "", capitalize(err.Error())+".")
		return
	}
	s.settle()
	s.showSettings(w, r, true, "Deleted "+name+".", "")
}
