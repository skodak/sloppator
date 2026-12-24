// Package gen turns what the user asks for (a prompt revision with a preset,
// size and seed; an image made again; a redraw) into an mlx-serve request, runs it,
// and records the image. The queue of the web UI uses it.
package gen

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// DefaultStrength is the image-to-image strength of a redraw: 0.5 keeps the
// composition and adds detail (tested 2026-12-18; 0.3 was visibly softer).
const DefaultStrength = 0.5

const (
	Generate   = "generate"
	Regenerate = "regenerate" // "Generate image" in the UI
	Redraw     = "redraw"
	Edit       = "edit"
)

// Spec is one image to make. It is also what an image job stores as params.
//   - generate: RevisionID, PresetName, Override, Size, Seed;
//   - generate a video: the same, Seconds, and SourceImageID, the image it begins with, and LastImageID (0 = none);
//   - edit: the same, and SourceImageID, the image to change. Size "" = like it;
//   - Regenerate: SourceImageID, Seed (nil = the source's own), LoRAs, Settings and
//     PresetName (none = as in the stored request). The UI calls it "Generate image";
//   - Redraw: SourceImageID, Size, Strength, Seed (nil = the source's own),
//     PresetName ("" = the source's own settings). The size may stay the same.
type Spec struct {
	Origin        string    `json:"origin,omitempty"` // "" = generate
	RevisionID    int64     `json:"revision_id,omitempty"`
	PresetName    string    `json:"preset_name,omitempty"`
	Override      *Override `json:"override,omitempty"`
	Size          string    `json:"size,omitempty"`
	Seed          *int64    `json:"seed,omitempty"`
	Seconds       int       `json:"seconds,omitempty"` // of a video
	SourceImageID int64     `json:"source_drip_id,omitempty"`
	LastImageID   int64     `json:"last_drip_id,omitempty"` // of a video: the image it ends with
	// Pictures are what a video follows instead, in the order of their numbers (TakesPictures).
	Pictures []int64  `json:"picture_drip_ids,omitempty"`
	Strength *float64 `json:"strength,omitempty"`
	// LoRAs are all LoRAs of a Regenerate in their order, with their strengths; with
	// NoLoRAs none at all. Else those of the image.
	LoRAs   []config.LoRA `json:"loras,omitempty"`
	NoLoRAs bool          `json:"no_loras,omitempty"`
	// Settings replace those of the stored request in a Regenerate.
	Settings *Settings `json:"settings,omitempty"`
}

// Settings are all three at once: 0, nil and "" are the model's own.
type Settings struct {
	Steps          int      `json:"steps,omitempty"`
	GuidanceScale  *float64 `json:"guidance_scale,omitempty"`
	NegativePrompt string   `json:"negative_prompt,omitempty"`
}

// RandomSeed is a fresh seed in mlx-serve's range.
func RandomSeed() int64 {
	n, err := rand.Int(rand.Reader, big.NewInt(1<<31))
	if err != nil {
		panic(err)
	}
	return n.Int64()
}

// Job is a prepared generation: the request to send and the image record
// to save it under.
type Job struct {
	Req      mlx.ImageRequest
	Video    *mlx.VideoRequest // instead of Req, for a video
	last     int64             // the image it ends with
	pictures []int64           // or those it follows
	Image    store.Image       // without ID/UUID/File; filled by Run
}

// Model is the one it runs on.
func (j *Job) Model() string { return j.Image.Model }

// Prepare resolves a spec against today's config (generate) or the source
// image's stored request (Regenerate, Redraw). Nothing is sent.
func Prepare(cfg *config.Config, st *store.Store, sp Spec) (*Job, error) {
	switch sp.Origin {
	case "", Generate, Edit:
		return prepareGenerate(cfg, st, sp)
	case Regenerate, Redraw:
		return prepareFromImage(cfg, st, sp)
	}
	return nil, fmt.Errorf("unknown origin %q", sp.Origin)
}

func prepareGenerate(cfg *config.Config, st *store.Store, sp Spec) (*Job, error) {
	v, err := st.Revision(sp.RevisionID)
	if err != nil {
		return nil, fmt.Errorf("prompt revision: %w", err)
	}
	p, err := st.Prompt(v.PromptID)
	if err != nil {
		return nil, err
	}
	if p.Video() {
		return prepareVideo(cfg, st, sp, v)
	}
	preset, err := cfg.Preset(config.Image, sp.PresetName)
	if err != nil {
		return nil, err
	}
	if preset, err = sp.Override.Apply(preset); err != nil {
		return nil, err
	}
	size := sp.Size
	if p.Edits() != (sp.Origin == Edit) {
		return nil, errors.New("this text does not fit: it describes an image or says how to change one")
	}
	var src store.Image
	if sp.Origin == Edit {
		if v.Number == 0 {
			return nil, ErrNoText
		}
		if src, err = st.Image(sp.SourceImageID); err != nil {
			return nil, fmt.Errorf("the image to edit: %w", err)
		}
		if src.PromptID != v.PromptID {
			return nil, errors.New("the image to edit belongs to another prompt")
		}
		if size == "" {
			size = SizeLike(src.Size)
		}
	}
	if size == "" {
		size = cfg.SizeList()[0]
	}
	if size != "" && !config.ValidSize(size) {
		return nil, fmt.Errorf("bad size %q: expected WxH, e.g. 512x512", size)
	}
	seed := RandomSeed()
	if sp.Seed != nil {
		seed = *sp.Seed
	}
	j := &Job{Req: mlx.ImageRequest{Prompt: v.Text, Size: size, Seed: seed}, Image: store.Image{
		PromptID:   v.PromptID,
		RevisionID: v.ID,
		Origin:     Generate,
		Endpoint:   cfg.Endpoint,
		Prompt:     v.Text,
		Size:       size,
		Seed:       seed,
	}}
	if sp.Origin == Edit {
		j.Req.Mode, j.Image.Origin = mlx.ModeEdit, Edit
		j.Image.SourceImageID.Int64, j.Image.SourceImageID.Valid = src.ID, true
		if j.Req.Image, err = pngBase64(st, src.ID); err != nil {
			return nil, err
		}
	}
	j.usePreset(sp.PresetName, preset)
	return j, nil
}

// SizeLike is the size to edit an image at: its own, on the grid of 32 pixels that
// the models work in, with the long side at most maxSide. "" if it has none.
func SizeLike(size string) string {
	w, h, ok := dims(size)
	if !ok {
		return ""
	}
	if long := max(w, h); long > maxSide {
		w, h = w*maxSide/long, h*maxSide/long
	}
	return fmt.Sprintf("%dx%d", max(1, w/32)*32, max(1, h/32)*32)
}

// usePreset sets everything a preset decides, in the request and the record.
func (j *Job) usePreset(name string, p config.Preset) {
	r, img := &j.Req, &j.Image
	r.Model, r.Steps, r.GuidanceScale, r.NegativePrompt = p.Model, p.Steps, p.GuidanceScale, p.NegativePrompt
	img.PresetName, img.Model, img.Steps, img.GuidanceScale, img.NegativePrompt = name, p.Model, p.Steps, p.GuidanceScale, p.NegativePrompt
	r.LoRAPaths, r.LoRAScales, img.LoRAs = nil, nil, nil
	for _, l := range p.Used() {
		r.LoRAPaths = append(r.LoRAPaths, l.Path)
		r.LoRAScales = append(r.LoRAScales, l.Scale)
		img.LoRAs = append(img.LoRAs, store.LoRA{Path: l.Path, Scale: l.Scale})
	}
}

// prepareFromImage resends a stored request: as is with maybe another seed
// (Regenerate), or as image-to-image from the image's own PNG at another size
// (Redraw). Today's config.json plays no part, unless the spec names a config.
func prepareFromImage(cfg *config.Config, st *store.Store, sp Spec) (*Job, error) {
	src, err := st.Image(sp.SourceImageID)
	if err != nil {
		return nil, fmt.Errorf("source image: %w", err)
	}
	if src.Video() {
		return nil, errors.New("a video cannot be made again yet: generate it from its text")
	}
	// An edit's text does not describe the picture: it is only made again as it was,
	// the same change of the same image, with its own model.
	again := src.Origin == Edit && sp.Origin == Regenerate && sp.PresetName == ""
	if src.Origin == "start" || src.Origin == Edit && !again {
		return nil, errors.New("only an image made from a description can be redrawn")
	}
	req, refID, err := mlx.ParseStored(src.Request)
	if err != nil {
		return nil, fmt.Errorf("source image #%d request: %w", src.ID, err)
	}
	img := src
	img.ID, img.UUID, img.File = 0, "", ""
	img.CreatedAt, img.Duration = time.Time{}, 0
	img.Favorite, img.Seen = false, false
	img.JobID.Valid = false
	img.Origin = sp.Origin
	img.SourceImageID.Int64, img.SourceImageID.Valid = src.ID, true
	if again { // still an edit, of the image the first one changed
		img.Origin = Edit
	}

	switch sp.Origin {
	case Regenerate:
		if refID != 0 { // regenerating a redraw: the same source again
			if req.Image, err = pngBase64(st, refID); err != nil {
				return nil, err
			}
			img.SourceImageID.Int64 = refID
		}
		if sp.Seed != nil {
			req.Seed = *sp.Seed
		}
		if len(sp.LoRAs) > 0 || sp.NoLoRAs {
			req.LoRAPaths, req.LoRAScales, img.LoRAs = nil, nil, nil
			for _, l := range sp.LoRAs {
				req.LoRAPaths = append(req.LoRAPaths, l.Path)
				req.LoRAScales = append(req.LoRAScales, l.Scale)
				img.LoRAs = append(img.LoRAs, store.LoRA{Path: l.Path, Scale: l.Scale})
			}
		}
		if sp.PresetName != "" { // made again with another model preset: its model, and its
			// settings unless others are given; the image's text, seed and size
			p, err := cfg.Preset(config.Image, sp.PresetName)
			if err != nil {
				return nil, err
			}
			req.Model, img.Model, img.PresetName = p.Model, p.Model, sp.PresetName
			if sp.Settings == nil {
				sp.Settings = &Settings{Steps: p.Steps, GuidanceScale: p.GuidanceScale, NegativePrompt: p.NegativePrompt}
			}
		}
		if o := sp.Settings; o != nil {
			req.Steps, req.GuidanceScale, req.NegativePrompt = o.Steps, o.GuidanceScale, o.NegativePrompt
			img.Steps, img.GuidanceScale, img.NegativePrompt = o.Steps, o.GuidanceScale, o.NegativePrompt
		}
	case Redraw:
		if !config.ValidSize(sp.Size) {
			return nil, fmt.Errorf("bad size %q: expected WxH, e.g. 1024x1024", sp.Size)
		}
		req.Size = sp.Size
		if sp.Seed != nil {
			req.Seed = *sp.Seed
		}
		strength := DefaultStrength
		if sp.Strength != nil {
			strength = *sp.Strength
		}
		req.Strength = &strength
		if req.Image, err = pngBase64(st, src.ID); err != nil {
			return nil, err
		}
	}
	img.Seed, img.Size = req.Seed, req.Size
	img.Endpoint = cfg.Endpoint
	j := &Job{Req: req, Image: img}
	if sp.Origin == Redraw && sp.PresetName != "" {
		preset, err := cfg.Preset(config.Image, sp.PresetName)
		if err != nil {
			return nil, err
		}
		j.usePreset(sp.PresetName, preset)
	}
	return j, nil
}

func pngBase64(st *store.Store, imageID int64) (string, error) {
	img, err := st.Image(imageID)
	if err != nil {
		return "", fmt.Errorf("source image #%d: %w", imageID, err)
	}
	b, err := os.ReadFile(filepath.Join(st.Dir, filepath.FromSlash(img.File)))
	if err != nil {
		return "", err
	}
	// The model is to look at the picture, not read what a file older than
	// that rule (or one put there by hand) says about it.
	if b, err = store.CleanPNG(b); err != nil {
		return "", fmt.Errorf("source image #%d: %w", imageID, err)
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// Client sends the requests; *mlx.Client is the real one.
type Client interface {
	GenerateImage(ctx context.Context, req mlx.ImageRequest, onProgress func(mlx.Progress)) ([]byte, error)
	GenerateVideo(ctx context.Context, req mlx.VideoRequest, onProgress func(mlx.Progress), frame func(v *mlx.Video, n int, rgb []byte) error) (*mlx.Video, error)
}

// Run sends the request, streaming progress (with previews when preview is
// set), and records the image. jobID links the image to its queue job (0 =
// none).
func (j *Job) Run(ctx context.Context, client Client, st *store.Store, jobID int64, preview bool, onProgress func(mlx.Progress)) (*store.Image, error) {
	if j.Video != nil {
		return j.runVideo(ctx, client, st, jobID, preview, onProgress)
	}
	req := j.Req
	if preview {
		req.Preview, req.PreviewMaxSide = true, 256
	}
	stored, err := req.StoredJSON(j.Image.SourceImageID.Int64)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	png, err := client.GenerateImage(ctx, req, onProgress)
	if err != nil {
		return nil, err
	}
	img := j.Image
	img.Request = stored
	img.Duration = time.Since(start)
	if jobID != 0 {
		img.JobID.Int64, img.JobID.Valid = jobID, true
	}
	if err := st.AddImage(&img, png); err != nil {
		return nil, err
	}
	return &img, nil
}

// ParseSeeds reads a seeds field: "" = none, else numbers separated by
// commas or spaces.
func ParseSeeds(s string) ([]int64, error) {
	var out []int64
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		n, err := strconv.ParseInt(f, 10, 64)
		if err != nil || n < 0 || n >= 1<<53 {
			return nil, fmt.Errorf("seed %q is not a whole number", f)
		}
		out = append(out, n)
	}
	return out, nil
}

// SameShape tells whether two sizes have the same aspect ratio, within 2%. A redraw in
// another one loses edges: mlx-serve takes the middle, it never stretches.
func SameShape(a, b string) bool {
	aw, ah, ok1 := dims(a)
	bw, bh, ok2 := dims(b)
	if !ok1 || !ok2 {
		return false
	}
	r := float64(aw) / float64(ah) / (float64(bw) / float64(bh))
	return r < 1.02 && r > 1/1.02
}

// maxSide is the longest side Qwen-Image makes.
const maxSide = 2048

// VariationSizes are n sizes of about the same shape: size itself, then the
// short side growing by step pixels each time. Where that would pass maxSide,
// the rest are smaller than size instead. The same image at slightly different
// sizes comes out with other details (a face changes its expression). Models
// snap sizes to a grid, Qwen-Image to 32 pixels: with smaller steps some of
// its images come out the same.
func VariationSizes(size string, n, step int) []string {
	w, h, ok := dims(size)
	if !ok || step <= 0 {
		return nil
	}
	grid := 16
	if step%32 == 0 {
		grid = 32
	}
	short, long := min(w, h), max(w, h)
	at := func(k int) (string, int) {
		s := short/grid*grid + k*step
		l := int(math.Round(float64(long)*float64(s)/float64(short)/float64(grid))) * grid
		if w > h {
			return fmt.Sprintf("%dx%d", l, s), l
		}
		return fmt.Sprintf("%dx%d", s, l), l
	}
	out := []string{size}
	for k := 1; len(out) < n; k++ {
		s, l := at(k)
		if !config.ValidSize(s) || (l > maxSide && long <= maxSide) {
			break
		}
		out = append(out, s)
	}
	for k := -1; len(out) < n; k-- {
		s, _ := at(k)
		if !config.ValidSize(s) {
			break
		}
		out = append(out, s)
	}
	return out
}

func dims(s string) (int, int, bool) {
	a, b, ok := strings.Cut(s, "x")
	w, err1 := strconv.Atoi(a)
	h, err2 := strconv.Atoi(b)
	return w, h, ok && err1 == nil && err2 == nil && w > 0 && h > 0
}

// ErrNoText is returned when a prompt has no saved text to generate from.
var ErrNoText = errors.New("the prompt has no text yet")
