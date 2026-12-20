package webui

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// infoRow is one line about an image. Now is what its image model has today,
// when that is something else.
type infoRow struct{ Label, Value, Now string }

type infoDialog struct {
	Image store.Image
	Name  string // of the image model
	Rows  []infoRow
}

// Text is all of it, to copy.
func (d infoDialog) Text() string {
	var b strings.Builder
	for _, r := range d.Rows {
		fmt.Fprintf(&b, "%s: %s\n", r.Label, r.Value)
	}
	if d.Image.Prompt == "" {
		return b.String()
	}
	return b.String() + "\nPrompt:\n" + d.Image.Prompt
}

func infoSteps(n int) string {
	if n == 0 {
		return "model's own"
	}
	return strconv.Itoa(n)
}

func infoGuidance(g *float64) string {
	if g == nil {
		return "model's own"
	}
	return num(*g)
}

func infoLoRAs(ls []config.LoRA) string {
	var out []string
	for _, l := range ls {
		out = append(out, filepath.Base(l.Path)+" ×"+num(l.Scale))
	}
	return orNone(strings.Join(out, ", "))
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// imageInfo tells what the image was made from, as recorded with it.
func (s *Server) imageInfo(img store.Image) (infoDialog, error) {
	d := infoDialog{Image: img, Name: img.ConfigName}
	p, err := s.st.Prompt(img.PromptID)
	if err != nil {
		return d, err
	}
	ver, err := s.st.Version(img.VersionID)
	if err != nil {
		return d, err
	}
	if img.Origin == "start" {
		d.Rows = []infoRow{{Label: "Start image of", Value: promptName(p)}, {Label: "From", Value: orNone(ver.Note)},
			{Label: "Size", Value: img.Size}, {Label: "Added", Value: img.CreatedAt.Local().Format("2 Jan 2006 15:04")}, {Label: "File", Value: img.File}}
		return d, nil
	}
	req, source, err := mlx.ParseStored(img.Request)
	if err != nil {
		return d, err
	}
	var loras []config.LoRA
	for _, l := range img.LoRAs {
		loras = append(loras, config.LoRA{Path: l.Path, Scale: l.Scale})
	}
	now, known := s.cfg().Configs[img.ConfigName]
	add := func(label, value string) { d.Rows = append(d.Rows, infoRow{Label: label, Value: value}) }
	compare := func(label, value, today string) {
		if !known || today == value {
			today = ""
		}
		d.Rows = append(d.Rows, infoRow{label, value, today})
	}
	name := img.ConfigName
	if !known {
		name += " (not in Settings any more)"
	}
	add("Image model", name)
	compare("Model", img.Model, now.Model)
	add("Size", orModels(img.Size))
	add("Seed", strconv.FormatInt(img.Seed, 10))
	compare("Steps", infoSteps(img.Steps), infoSteps(now.Steps))
	compare("Guidance", infoGuidance(img.GuidanceScale), infoGuidance(now.GuidanceScale))
	compare("Negative prompt", orNone(img.NegativePrompt), orNone(now.NegativePrompt))
	compare("LoRAs", infoLoRAs(loras), infoLoRAs(now.LoRAs))
	// The same names and strengths, but other files.
	if i := len(d.Rows) - 1; known && d.Rows[i].Now == "" && !slices.Equal(loras, now.LoRAs) {
		d.Rows[i].Now = "files in another folder"
	}
	if source != 0 {
		from := fmt.Sprintf("image #%d", source)
		if req.Strength != nil {
			from += ", strength " + num(*req.Strength)
		}
		label := "Redrawn from"
		if img.Origin == gen.Edit {
			label = "Edited from"
		}
		add(label, from)
	}
	if img.Origin == gen.Replay && img.SourceImageID.Valid && img.SourceImageID.Int64 != source {
		add("Regenerated from", fmt.Sprintf("image #%d", img.SourceImageID.Int64))
	}
	title := "#" + strconv.FormatInt(p.ID, 10)
	if p.Title != "" {
		title = p.Title + " (" + title + ")"
	}
	add("Made from", fmt.Sprintf("rev%d of %s", ver.Number, title))
	add("Made", fmt.Sprintf("%s, in %.1f s", img.CreatedAt.Local().Format("2 Jan 2006 15:04"), img.Duration.Seconds()))
	add("File", img.File)
	return d, nil
}

func orModels(s string) string {
	if s == "" {
		return "model's own"
	}
	return s
}

func (s *Server) handleImageInfo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	if err != nil {
		fail(w, err)
		return
	}
	d, err := s.imageInfo(img)
	if err != nil {
		serverError(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "infodialog", v)
}
