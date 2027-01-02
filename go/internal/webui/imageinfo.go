package webui

import (
	"encoding/json"
	"errors"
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

// infoRow is one line about an image. Now is what its model preset has today, and
// Shown what the image on the stage has, when that is something else.
type infoRow struct {
	Label, Value, Now, Shown string
	Image                    *infoImage // what Value begins with
}

// infoImage is an image this one was made from, to open it.
type infoImage struct {
	Key                    string // data-image of its thumbnail in the history or the archive
	URL, Thumb, Name, Rest string // no Thumb: only a link
	Before                 string // text before the link
}

// Plain is a row that tells nothing: left out where there is little room.
func (r infoRow) Plain() bool {
	return r.Now == "" && r.Shown == "" && (r.Value == "none" || r.Value == "model's own")
}

// sourceRow names another image. Its id is not taken again while an image made
// from it exists: new ids are above all others.
// known is the lineage of that, for one that is deleted.
func (s *Server) sourceRow(label string, id int64, rest string, known *store.Origin) (infoRow, error) {
	row := infoRow{Label: label, Value: fmt.Sprintf("image #%d", id)}
	img, err := s.st.Image(id)
	if err == nil {
		row.Value = fmt.Sprintf("%s #%d", img.Media, id)
	}
	if errors.Is(err, store.ErrNotFound) {
		if known != nil && known.Drip == id {
			row, err := s.originRow(label, *known)
			if row.Value += rest; row.Image != nil {
				row.Image.Rest += rest
			}
			return row, err
		}
		row.Value += " (deleted)" + rest
		return row, nil
	} else if err != nil {
		return row, err
	}
	p, err := s.st.Prompt(img.PromptID)
	if err != nil {
		return row, err
	}
	row.Image = &infoImage{Key: strconv.FormatInt(id, 10), URL: sel{Folder: p.FolderID, Prompt: p.ID, Image: id}.URL(), Thumb: "/img/" + img.UUID + ".thumb", Name: row.Value, Rest: rest}
	row.Value += rest
	return row, nil
}

// materialRow does it for one of the source media.
func (s *Server) materialRow(label string, id int64, rest string, known *store.Origin) (row infoRow, err error) {
	x, err := s.st.Source(id)
	switch {
	case err == nil:
		row, err = s.originRow(label, *x.OriginOf())
	case !errors.Is(err, store.ErrNotFound):
		return row, err
	case known != nil && known.Made == "start" && known.Drip == id:
		row, err = s.originRow(label, *known)
	default:
		return infoRow{Label: label, Value: "an image (deleted)" + rest}, nil
	}
	if row.Value += rest; row.Image != nil {
		row.Image.Rest += rest
	}
	return row, err
}

func frameNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(", frame %d", n)
}

type infoDialog struct {
	Image store.Image
	Name  string // of the model preset
	Rows  []infoRow
	Like  bool // a new prompt can start from it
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

func infoWeights(w []float64) string {
	if w == nil {
		return "model's own"
	}
	return nums(w)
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
	d := infoDialog{Image: img, Name: img.PresetName}
	p, err := s.st.Prompt(img.PromptID)
	if err != nil {
		return d, err
	}
	d.Like = img.Prompt != ""
	rev, err := s.st.Revision(img.RevisionID)
	if err != nil {
		return d, err
	}
	req, ref, refs, err := mlx.ParseStored(img.Request)
	if err != nil {
		return d, err
	}
	source := ref.ID()
	var loras []config.LoRA
	for _, l := range img.LoRAs {
		loras = append(loras, config.LoRA{Path: l.Path, Scale: l.Scale})
	}
	now, known := s.cfg().Presets[img.PresetName]
	add := func(label, value string) { d.Rows = append(d.Rows, infoRow{Label: label, Value: value}) }
	compare := func(label, value, today string) {
		if !known || today == value {
			today = ""
		}
		d.Rows = append(d.Rows, infoRow{Label: label, Value: value, Now: today})
	}
	name := img.PresetName
	if !known {
		name += " (not in Settings any more)"
	}
	add("Model preset", name)
	compare("Model", img.Model, now.Model)
	if img.Audio() {
		var si gen.SoundInfo
		_ = json.Unmarshal(img.Settings, &si)
		add("Length", fmt.Sprintf("%.1f s, %g kHz", img.Length.Seconds(), float64(si.Rate)/1000))
		was := config.Preset{Media: img.Media, Model: img.Model}
		if known {
			was.Family = now.Family
		}
		if v := mlx.SoundVoice(img.Request); v != "" {
			add("Voice", gen.VoiceName(was, v))
		}
		if id := mlx.SoundSource(img.Request); id != 0 {
			label, how := "Voice copied from", ""
			if img.Music() {
				label, how = "Cover of", fmt.Sprintf("%.0f%%", 100*mlx.SoundStrength(img.Request))
			}
			row, err := s.materialRow(label, id, "", img.Lineage.Of(id))
			if err != nil {
				return d, err
			}
			d.Rows = append(d.Rows, row)
			if how != "" {
				add("Follows it", how)
			}
		}
		if was.HasLanguage() && mlx.SoundLanguage(img.Request) != "" {
			compare("Language", config.LanguageName(mlx.SoundLanguage(img.Request)), config.LanguageName(now.Language))
		}
	} else {
		add("Size", orModels(img.Size))
	}
	if img.Video() {
		var vi gen.VideoInfo
		_ = json.Unmarshal(img.Settings, &vi)
		length := fmt.Sprintf("%.1f s, %d frames a second", img.Length.Seconds(), vi.FPS)
		if !vi.Sound {
			length += ", no sound"
		}
		add("Length", length)
		// What was sent tells its family, not what the model preset says now.
		was := config.Preset{Media: config.Video, Model: img.Model}
		pictures, videos, audios := mlx.VideoRefs(img.Request)
		if len(pictures)+len(videos)+len(audios) > 0 && !gen.TakesPictures(was) {
			was.Family = config.MiniMaxRefs
		}
		if gen.HasModes(was) {
			compare("Mode", config.ModeName(mlx.VideoPipeline(img.Request)), config.ModeName(now.Mode))
		}
		if gen.TakesPictures(was) {
			compare("Source detail", config.DetailName(mlx.VideoRefSize(img.Request)), config.DetailName(now.Detail))
		}
		first, last := mlx.VideoImages(img.Request)
		frames := mlx.VideoFrames(img.Request)
		type source struct {
			label string
			id    int64
		}
		from := []source{{"Begins with", first}, {"Ends with", last}}
		from = append(from, source{"Made to the sound of", mlx.VideoSound(img.Request)})
		for i, id := range pictures {
			from = append(from, source{fmt.Sprintf("Picture %d", i+1), id})
		}
		for i, id := range videos {
			from = append(from, source{fmt.Sprintf("Video %d", i+1), id})
		}
		for i, id := range audios {
			from = append(from, source{fmt.Sprintf("Audio %d", i+1), id})
		}
		for _, x := range from {
			if x.id == 0 {
				continue
			}
			row, err := s.materialRow(x.label, x.id, frameNote(frames[x.id]), img.Lineage.Of(x.id))
			if err != nil {
				return d, err
			}
			d.Rows = append(d.Rows, row)
		}
	}
	add("Seed", strconv.FormatInt(img.Seed, 10))
	compare("Steps", infoSteps(img.Steps), infoSteps(now.Steps))
	if !img.Audio() { // which has nothing else
		compare("Guidance", infoGuidance(img.GuidanceScale), infoGuidance(now.GuidanceScale))
		compare("Negative prompt", orNone(img.NegativePrompt), orNone(now.NegativePrompt))
		if !img.Video() && (now.CondLayers() > 0 || req.CondGain != nil || req.CondWeights != nil) {
			g, w := gen.Cond(now)
			compare("Global gain", infoGuidance(req.CondGain), infoGuidance(g))
			compare("Layer weights", infoWeights(req.CondWeights), infoWeights(w))
		}
		compare("LoRAs", infoLoRAs(loras), infoLoRAs(now.Used()))
		// The same names and strengths, but other files.
		if i := len(d.Rows) - 1; known && d.Rows[i].Now == "" && !slices.Equal(loras, now.Used()) {
			d.Rows[i].Now = "files in another folder"
		}
	}
	if source != 0 {
		rest := ""
		if req.Strength != nil {
			rest = ", strength " + num(*req.Strength)
		}
		label := "Redrawn from"
		if img.Origin == gen.Edit {
			label = "Edited from"
		}
		of := s.sourceRow
		if ref.Source != 0 || img.SourceID.Valid {
			of = s.materialRow
		}
		if len(refs) > 0 {
			label = "Made from <Picture 1>"
		}
		row, err := of(label, source, rest+frameNote(ref.Frame), img.Lineage.Origin)
		if err != nil {
			return d, err
		}
		d.Rows = append(d.Rows, row)
		for i, r := range refs {
			var known *store.Origin
			if i < len(img.Lineage.With) {
				known = img.Lineage.With[i]
			}
			if row, err = s.materialRow(fmt.Sprintf("<Picture %d>", i+2), r.Source, frameNote(r.Frame), known); err != nil {
				return d, err
			}
			d.Rows = append(d.Rows, row)
		}
	}
	if img.Origin == gen.Regenerate && img.SourceImageID.Valid && img.SourceImageID.Int64 != source {
		row, err := s.sourceRow("Regenerated from", img.SourceImageID.Int64, "", img.Lineage.Origin)
		if err != nil {
			return d, err
		}
		d.Rows = append(d.Rows, row)
	}
	title := "#" + strconv.FormatInt(p.ID, 10)
	if p.Title != "" {
		title = p.Title + " (" + title + ")"
	}
	add("Made from", fmt.Sprintf("rev%d of %s", rev.Number, title))
	add("Made", fmt.Sprintf("%s, in %.1f s", img.CreatedAt.Local().Format("2 Jan 2006 15:04"), img.Duration.Seconds()))
	add("File", img.File)
	return d, nil
}

// infoCompared are the lines worth comparing between two images.
var infoCompared = []string{"Model preset", "Model", "Size", "Length", "Mode", "Source detail", "Seed", "Steps", "Guidance", "Negative prompt", "Global gain", "Layer weights", "LoRAs", "Made from"}

// compareInfo fills in Shown: what the image on the stage has where it differs.
func compareInfo(d, shown *infoDialog) {
	for i := range d.Rows {
		r := &d.Rows[i]
		if !slices.Contains(infoCompared, r.Label) {
			continue
		}
		for _, o := range shown.Rows {
			if o.Label == r.Label && o.Value != r.Value {
				r.Shown = o.Value
				if r.Label == "Made from" { // the same prompt, another revision
					r.Shown, _, _ = strings.Cut(o.Value, " of ")
				}
			}
		}
	}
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
	// The image on the stage, to mark what is different; it may be gone meanwhile.
	if with, _ := strconv.ParseInt(r.FormValue("with"), 10, 64); with > 0 && with != id {
		if other, err := s.st.Image(with); err == nil && other.PromptID == img.PromptID {
			o, err := s.imageInfo(other)
			if err != nil {
				serverError(w, err)
				return
			}
			compareInfo(&d, &o)
		}
	}
	// What it was made from comes first: a picture says more.
	slices.SortStableFunc(d.Rows, func(a, b infoRow) int {
		switch {
		case (a.Image != nil) == (b.Image != nil):
			return 0
		case a.Image != nil:
			return -1
		}
		return 1
	})
	copies, err := s.copyRows(img) // and at the end where it went
	if err != nil {
		serverError(w, err)
		return
	}
	d.Rows = append(d.Rows, copies...)
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "imageinfo", v)
}
