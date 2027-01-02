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
	"slices"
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
//   - generate a video: the same, Seconds, and the sources it begins and ends with (0 = none), or follows;
//   - generate a sound or music: the same with Seconds, without a size and sources;
//   - edit: the same, and SourceID, the source to change, or Pictures, all of several. Size "" = like the first;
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
	Seconds       int       `json:"seconds,omitempty"`        // of a video or sound
	Voice         string    `json:"voice,omitempty"`          // of speech; or SourceID, also in Audios, has the voice to copy
	Cover         float64   `json:"cover_strength,omitempty"` // of a song: how closely it follows the old one, SourceID, also in Audios; 0 = as closely as it can
	SourceImageID int64     `json:"source_drip_id,omitempty"`
	SourceID      int64     `json:"source_id,omitempty"`      // store.Source.ID, as the next ones
	LastSourceID  int64     `json:"last_source_id,omitempty"` // of a video: what it ends with
	// Pictures are what a video follows instead (TakesPictures), or an edit is made from, in the order of their numbers.
	Pictures []int64 `json:"picture_source_ids,omitempty"`
	// Videos are those it follows whole, with numbers of their own.
	Videos []int64 `json:"video_source_ids,omitempty"`
	// Audios are those of which it follows the sound.
	Audios []int64 `json:"audio_source_ids,omitempty"`
	// Frames are those to use of the sources that are videos, by their ids.
	Frames   map[int64]int `json:"frames,omitempty"`
	Strength *float64      `json:"strength,omitempty"`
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
	Sound    *mlx.SoundRequest // or for a sound
	image    mlx.Ref           // the picture in Req
	last     int64             // the source it ends with
	pictures []int64           // or those it follows
	videos   []int64           // and those it follows whole
	audios   []int64           // and those whose sound it follows
	frames   map[int64]int     // of those that are videos
	refs     []mlx.Ref         // of an edit, those in Req.Refs; of a video, all it follows
	Image    store.Image       // without ID/UUID/File; filled by Run
}

// Model is the one it runs on.
func (j *Job) Model() string { return j.Image.Model }

// Prepare resolves a spec against today's config (generate) or the source
// image's stored request (Regenerate, Redraw). Nothing is sent.
func Prepare(cfg *config.Config, st *store.Store, sp Spec) (j *Job, err error) {
	switch sp.Origin {
	case "", Generate, Edit:
		j, err = prepareGenerate(cfg, st, sp)
	case Regenerate, Redraw:
		j, err = prepareFromImage(cfg, st, sp)
	default:
		return nil, fmt.Errorf("unknown origin %q", sp.Origin)
	}
	if err == nil && j.Image.SourceID.Valid { // now, as the source can be deleted while the result is made
		id := j.Image.SourceID.Int64
		refs := append([]mlx.Ref{{Source: id, Frame: max(sp.Frames[id], j.image.Frame)}}, j.refs...)
		if len(j.refs) > 0 && j.refs[0] == refs[0] { // not where a video is there for a frame and for its sound
			refs = refs[1:]
		}
		var all []store.Source
		for _, r := range refs {
			x, err := st.Source(r.Source)
			if err != nil {
				return nil, err
			}
			x.Use = store.Use{As: store.AsPicture, Frame: r.Frame}
			if slices.Contains(sp.Videos, x.ID) {
				x.Use.As = store.AsVideo
			} else if slices.Contains(sp.Audios, x.ID) {
				x.Use.As = store.AsSound
			}
			all = append(all, x)
		}
		j.Image.Lineage = store.MadeFrom(all)
	}
	if err == nil && j.Video != nil && j.Video.Last != "" && j.last != sp.SourceID { // the loop of an old job has it already
		x, err := st.Source(j.last)
		if err != nil {
			return nil, err
		}
		x.Use = store.Use{As: store.AsPicture, Frame: sp.Frames[j.last]}
		j.Image.Lineage.EndsWith(x)
	}
	return j, err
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
	if p.Audio() {
		return prepareSound(cfg, st, sp, p.Media, v)
	}
	preset, err := cfg.Preset(config.Image, sp.PresetName)
	if err != nil {
		return nil, err
	}
	if preset, err = sp.Override.Apply(preset); err != nil {
		return nil, err
	}
	size := sp.Size
	var image string
	var more []string
	var refs []mlx.Ref
	if len(sp.Pictures) > 0 {
		sp.SourceID = sp.Pictures[0]
	}
	ref := mlx.Ref{Source: sp.SourceID, Drip: sp.SourceImageID, Frame: sp.Frames[sp.SourceID]} // a drip only in a job from before there were sources
	if sp.Origin == Edit {
		var its string
		if image, its, ref, err = picture(st, ref, v.PromptID); err != nil {
			return nil, fmt.Errorf("the image to edit: %w", err)
		}
		if len(sp.Pictures) > 1 {
			if err := CheckEdit(preset, len(sp.Pictures)); err != nil {
				return nil, err
			}
			for _, id := range sp.Pictures[1:] {
				refs = append(refs, mlx.Ref{Source: id, Frame: sp.Frames[id]})
			}
			if more, err = pictures(st, refs, v.PromptID); err != nil {
				return nil, err
			}
		}
		if size == "" {
			size = SizeLike(its)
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
		j.Req.Image, j.Req.Refs = image, more
		j.from(ref)
		j.refs = refs
	}
	j.usePreset(sp.PresetName, preset)
	return j, nil
}

// CheckEdit tells whether a model can edit from so many images, where the limit of mlx-serve is known.
func CheckEdit(p config.Preset, images int) error {
	most := images
	switch p.WorksLike() {
	case config.QwenImage:
		most = 10
	case config.Flux2:
		most = 4
	}
	if images > most {
		return fmt.Errorf("this model edits from %d images at most: take Use from the others", most)
	}
	return nil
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
	if !p.TakesGuidance() { // typed for another model of the preset, or before this was known
		p.GuidanceScale, p.NegativePrompt = nil, ""
	}
	r.Model, r.Steps, r.GuidanceScale, r.NegativePrompt = p.Model, p.Steps, p.GuidanceScale, p.NegativePrompt
	img.PresetName, img.Model, img.Steps, img.GuidanceScale, img.NegativePrompt = name, p.Model, p.Steps, p.GuidanceScale, p.NegativePrompt
	r.CondGain, r.CondWeights = Cond(p)
	r.LoRAPaths, r.LoRAScales, img.LoRAs = nil, nil, nil
	for _, l := range p.Used() {
		r.LoRAPaths = append(r.LoRAPaths, l.Path)
		r.LoRAScales = append(r.LoRAScales, l.Scale)
		img.LoRAs = append(img.LoRAs, store.LoRA{Path: l.Path, Scale: l.Scale})
	}
}

// ErrNoGuidance is returned for a guidance or a negative prompt for a model that takes neither.
var ErrNoGuidance = errors.New("this model takes no guidance, and so no negative prompt: leave them empty")

// MadeBy is what is known of the model an image is made again with: the preset to, else its own model
// with the family its preset says, else the one its id tells.
func MadeBy(cfg *config.Config, model, preset, to string) config.Preset {
	if p, ok := cfg.Presets[to]; ok && to != "" {
		return p
	}
	p := config.Preset{Model: model}
	if x, ok := cfg.Presets[preset]; ok && x.Model == model {
		p.Family = x.Family
	}
	return p
}

// Cond is the conditioning rebalance of a preset as it is sent: only what its model takes.
func Cond(p config.Preset) (gain *float64, weights []float64) {
	n := p.CondLayers()
	if n == 0 {
		return nil, nil
	}
	if len(p.CondWeights) == n {
		weights = p.CondWeights
	}
	return p.CondGain, weights
}

// prepareFromImage resends a stored request: as is with maybe another seed
// (Regenerate), or as image-to-image from the image's own PNG at another size
// (Redraw). Today's config.json plays no part, unless the spec names a config.
func prepareFromImage(cfg *config.Config, st *store.Store, sp Spec) (*Job, error) {
	src, err := st.Image(sp.SourceImageID)
	if err != nil {
		return nil, fmt.Errorf("source image: %w", err)
	}
	if src.Plays() {
		return nil, fmt.Errorf("a %s cannot be made again yet: generate it from its text", store.MediaWord(src.Media))
	}
	// An edit's text does not describe the picture: it is only made again as it was,
	// the same change of the same image, with its own model.
	again := src.Origin == Edit && sp.Origin == Regenerate && sp.PresetName == ""
	if src.Origin == Edit && !again {
		return nil, errors.New("only an image made from a description can be redrawn")
	}
	req, ref, refs, err := mlx.ParseStored(src.Request)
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
	img.SourceID.Valid = false
	if again { // still an edit, of the image the first one changed
		img.Origin = Edit
	}

	switch sp.Origin {
	case Regenerate:
		if ref.ID() != 0 { // regenerating a redraw: the same source again
			if req.Image, _, ref, err = picture(st, ref, src.PromptID); err != nil {
				return nil, err
			}
			if req.Refs, err = pictures(st, refs, src.PromptID); err != nil {
				return nil, err
			}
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
		given := sp.Settings != nil
		if sp.PresetName != "" { // made again with another model preset: its model, and its
			// settings unless others are given; the image's text, seed and size
			p, err := cfg.Preset(config.Image, sp.PresetName)
			if err != nil {
				return nil, err
			}
			req.Model, img.Model, img.PresetName = p.Model, p.Model, sp.PresetName
			req.CondGain, req.CondWeights = Cond(p)
			if sp.Settings == nil {
				sp.Settings = &Settings{Steps: p.Steps, GuidanceScale: p.GuidanceScale, NegativePrompt: p.NegativePrompt}
			}
		}
		if o := sp.Settings; o != nil {
			if (o.GuidanceScale != nil || o.NegativePrompt != "") && !MadeBy(cfg, req.Model, img.PresetName, "").TakesGuidance() {
				if !given {
					o.GuidanceScale, o.NegativePrompt = nil, ""
				} else {
					return nil, ErrNoGuidance
				}
			}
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
		if req.Image, err = pngBase64(st, src.File); err != nil {
			return nil, err
		}
		ref, refs = mlx.Ref{Drip: src.ID}, nil
	}
	img.Seed, img.Size = req.Seed, req.Size
	img.Endpoint = cfg.Endpoint
	j := &Job{Req: req, Image: img}
	if ref.ID() != 0 {
		j.from(ref)
		j.refs = refs
	}
	if sp.Origin == Redraw && sp.PresetName != "" {
		preset, err := cfg.Preset(config.Image, sp.PresetName)
		if err != nil {
			return nil, err
		}
		j.usePreset(sp.PresetName, preset)
	}
	return j, nil
}

// from notes what the picture in the request is.
func (j *Job) from(ref mlx.Ref) {
	j.image = ref
	j.Image.SourceImageID.Int64, j.Image.SourceImageID.Valid = ref.Drip, ref.Drip != 0
	j.Image.SourceID.Int64, j.Image.SourceID.Valid = ref.Source, ref.Source != 0
}

// picture is what a reference names, of the prompt it belongs to, with its size and what it is now: an old one can name
// a source by the id it had as a drip.
func picture(st *store.Store, ref mlx.Ref, promptID int64) (png, size string, now mlx.Ref, err error) {
	var file string
	var of int64
	if ref.Source == 0 {
		img, err := st.Image(ref.Drip)
		if err == nil && img.Plays() {
			err = fmt.Errorf("it is a %s", store.MediaWord(img.Media))
		}
		if errors.Is(err, store.ErrNotFound) {
			ref = mlx.Ref{Source: ref.Drip}
		} else if err != nil {
			return "", "", ref, err
		}
		file, size, of = img.File, img.Size, img.PromptID
	}
	if ref.Source != 0 {
		x, err := st.Source(ref.Source)
		if err != nil {
			return "", "", ref, fmt.Errorf("source image #%d: %w", ref.Source, err)
		}
		x.Use.Frame = ref.Frame
		file, size, of = x.PNG(), x.Size(), x.PromptID
	}
	if of != promptID {
		return "", "", ref, errors.New("the image belongs to another prompt")
	}
	png, err = pngBase64(st, file)
	return png, size, ref, err
}

func pictures(st *store.Store, refs []mlx.Ref, promptID int64) (pngs []string, err error) {
	for _, r := range refs {
		png, _, _, err := picture(st, r, promptID)
		if err != nil {
			return nil, err
		}
		pngs = append(pngs, png)
	}
	return pngs, nil
}

func pngBase64(st *store.Store, file string) (string, error) {
	b, err := os.ReadFile(filepath.Join(st.Dir, filepath.FromSlash(file)))
	if err != nil {
		return "", err
	}
	// The model is to look at the picture, not read what a file older than
	// that rule (or one put there by hand) says about it.
	if b, err = store.CleanPNG(b); err != nil {
		return "", fmt.Errorf("%s: %w", file, err)
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// Client sends the requests; *mlx.Client is the real one.
type Client interface {
	GenerateImage(ctx context.Context, req mlx.ImageRequest, onProgress func(mlx.Progress)) ([]byte, error)
	GenerateVideo(ctx context.Context, req mlx.VideoRequest, onProgress func(mlx.Progress), frame func(v *mlx.Video, n int, rgb []byte) error) (*mlx.Video, error)
	GenerateSound(ctx context.Context, req mlx.SoundRequest, onProgress func(mlx.Progress)) ([]byte, error)
}

// Run sends the request, streaming progress (with previews when preview is
// set), and records the image. jobID links the image to its queue job (0 =
// none).
func (j *Job) Run(ctx context.Context, client Client, st *store.Store, jobID int64, preview bool, onProgress func(mlx.Progress)) (*store.Image, error) {
	if j.Video != nil {
		return j.runVideo(ctx, client, st, jobID, preview, onProgress)
	}
	if j.Sound != nil {
		return j.runSound(ctx, client, st, jobID, onProgress)
	}
	req := j.Req
	if preview {
		req.Preview, req.PreviewMaxSide = true, 256
	}
	stored, err := req.StoredJSON(j.image, j.refs)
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
