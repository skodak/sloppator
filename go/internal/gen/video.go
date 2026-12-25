package gen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// VideoSizes are those of a list that a video can have: LTX wants multiples of 64, and mlx-serve
// sends only so much. Never empty: a list without any gives the built-in ones.
func VideoSizes(list []string) []string {
	var out []string
	for _, s := range list {
		if CheckVideo(s, 2) == nil {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return config.DefaultSizes
	}
	return out
}

const (
	// DefaultSeconds is the length of a video where none was chosen, in seconds, and
	// MaxSeconds the longest offered: LTX counts time on a scale of 20 seconds.
	DefaultSeconds = 4
	MaxSeconds     = 20
	videoFPS       = 24
	// maxVideoRGB is the most raw picture mlx-serve sends for one video.
	maxVideoRGB = 768 << 20
)

// VideoSizeLike is the size of a list to begin with for a video of an image: the nearest shape, as
// mlx-serve cuts off the edges to fit, the biggest of it that is not slow. Without an image ("")
// it is a landscape, which LTX does best.
func VideoSizeLike(size string, list []string) string {
	list = VideoSizes(list)
	w, h, ok := dims(size)
	if !ok {
		w, h = 3, 2
	}
	best, dist, area := list[0], math.Inf(1), 0
	for _, s := range list {
		vw, vh, _ := dims(s)
		if vw*vh > 1024*576 {
			continue
		}
		d := math.Abs(math.Log(float64(w*vh) / float64(h*vw)))
		if d < dist-0.001 || d < dist+0.001 && vw*vh > area {
			best, dist, area = s, d, vw*vh
		}
	}
	return best
}

// HasModes tells whether a video model has the modes of LTX. MiniMax ignores them.
func HasModes(p config.Preset) bool { return p.Model != "" && p.WorksLike() == config.LTX }

// ModeWithSound is the mode of a video that is made to a sound: 1-stage cannot do it.
func ModeWithSound(p config.Preset) string {
	if m := p.VideoMode(); m != config.OneStage || !HasModes(p) {
		return m
	}
	return config.TwoStage
}

// SoundSeconds is the length of a video with room for all of a sound, or as much as there can be.
func SoundSeconds(d time.Duration) int {
	return min(MaxSeconds, max(2, int(math.Ceil(d.Seconds()-0.05))))
}

// setMode puts the mode in, with the values of "Quality" and "Super Quality" of mlx-serve's own app; what is
// not set here is the same there and in the server's defaults. The fastest is what it does when nothing is said.
func setMode(r *mlx.VideoRequest, p config.Preset) error {
	if !HasModes(p) {
		return nil
	}
	switch p.VideoMode() {
	case config.OneStage:
	case config.TwoStage:
		r.Pipeline, r.STG = p.Mode, 1
	case config.TwoStageHQ:
		r.Pipeline = p.Mode
	default:
		return fmt.Errorf("unknown mode %q", p.Mode)
	}
	return nil
}

// videoFrames is the number of frames of a video that long: 8n+1 for LTX. MiniMax makes 17n+5, and mlx-serve
// takes the next higher one, which can be too much to send: so it is asked for the nearest that is not.
func videoFrames(p config.Preset, w, h, seconds int) int {
	n := seconds * videoFPS
	if p.WorksLike() == config.LTX {
		return n + 1
	}
	n = (n-5+8)/17*17 + 5
	for n > 22 && n*w*h*3 > maxVideoRGB {
		n -= 17
	}
	return n
}

// CheckVideo tells what is wrong with the size and length of a video.
func CheckVideo(size string, seconds int) error {
	w, h, ok := dims(size)
	if !ok || w%64 != 0 || h%64 != 0 {
		return fmt.Errorf("a video cannot have the size %q: both sides must be multiples of 64", size)
	}
	if seconds < 1 || seconds > MaxSeconds {
		return fmt.Errorf("a video can have 1 to %d seconds", MaxSeconds)
	}
	most := (maxVideoRGB/(w*h*3) - 1) / videoFPS
	if seconds > most {
		return fmt.Errorf("a video of %s can have at most %d seconds: choose a shorter or a smaller one", size, most)
	}
	return nil
}

func prepareVideo(cfg *config.Config, st *store.Store, sp Spec, v store.Revision) (*Job, error) {
	if sp.Origin != "" && sp.Origin != Generate {
		return nil, errors.New("a video can only be made from its text")
	}
	if strings.TrimSpace(v.Text) == "" {
		return nil, ErrNoText
	}
	preset, err := cfg.Preset(config.Video, sp.PresetName)
	if err != nil {
		return nil, err
	}
	if preset, err = sp.Override.Apply(preset); err != nil {
		return nil, err
	}
	size, seconds := sp.Size, sp.Seconds
	if size == "" {
		size = VideoSizeLike("", cfg.SizeList())
	}
	if seconds == 0 {
		seconds = DefaultSeconds
	}
	if err := CheckVideo(size, seconds); err != nil {
		return nil, err
	}
	seed := RandomSeed()
	if sp.Seed != nil {
		seed = *sp.Seed
	}
	w, h, _ := dims(size)
	j := &Job{
		Video: &mlx.VideoRequest{Model: preset.Model, Prompt: v.Text, Width: w, Height: h, Frames: videoFrames(preset, w, h, seconds), Seed: seed, Steps: preset.Steps},
		Image: store.Image{PromptID: v.PromptID, RevisionID: v.ID, Origin: Generate, Endpoint: cfg.Endpoint, Prompt: v.Text,
			PresetName: sp.PresetName, Model: preset.Model, Steps: preset.Steps, Size: size, Seed: seed},
	}
	if len(sp.Audios) > 0 {
		preset.Mode = ModeWithSound(preset)
	}
	if err := setMode(j.Video, preset); err != nil {
		return nil, err
	}
	for _, l := range preset.Used() {
		j.Video.LoRAPaths = append(j.Video.LoRAPaths, l.Path)
		j.Video.LoRAScales = append(j.Video.LoRAScales, l.Scale)
		j.Image.LoRAs = append(j.Image.LoRAs, store.LoRA{Path: l.Path, Scale: l.Scale})
	}
	source := func(id int64) (string, error) {
		if id == 0 {
			return "", nil
		}
		png, _, _, err := picture(st, mlx.Ref{Source: id, Frame: sp.Frames[id]}, v.PromptID)
		return png, err
	}
	if TakesPictures(preset) {
		if err := CheckFollowed(preset, len(sp.Pictures), len(sp.Videos), len(sp.Audios)); err != nil {
			return nil, err
		}
		for _, id := range sp.Pictures {
			p, err := source(id)
			if err != nil {
				return nil, err
			}
			j.Video.Refs = append(j.Video.Refs, p)
			j.refs = append(j.refs, mlx.Ref{Source: id, Frame: sp.Frames[id]})
		}
		for _, id := range sp.Videos {
			c, err := followedVideo(st, id, v.PromptID, j.Video.Frames)
			if err != nil {
				return nil, err
			}
			j.Video.RefVideos = append(j.Video.RefVideos, c)
			j.refs = append(j.refs, mlx.Ref{Source: id})
		}
		for _, id := range sp.Audios {
			a, err := followedAudio(st, id, v.PromptID, j.Video.Frames)
			if err != nil {
				return nil, err
			}
			j.Video.RefAudios = append(j.Video.RefAudios, a)
			j.refs = append(j.refs, mlx.Ref{Source: id})
		}
		j.pictures, j.videos, j.audios = sp.Pictures, sp.Videos, sp.Audios
		if preset.Detail == config.DetailMax && len(sp.Pictures) > 0 {
			j.Video.RefSize = config.DetailMax
		}
	} else {
		if j.Video.First, err = source(sp.SourceID); err != nil {
			return nil, err
		}
		if j.Video.Last, err = source(sp.LastSourceID); err != nil {
			return nil, err
		}
		if len(sp.Audios) > 0 && HasModes(preset) {
			id := sp.Audios[0]
			if j.Video.Audio, err = soundtrack(st, id, v.PromptID, j.Video.Frames); err != nil {
				return nil, err
			}
			j.audios, j.refs = []int64{id}, []mlx.Ref{{Source: id}}
			if sp.SourceID == 0 {
				sp.SourceID = id
			}
		}
	}
	j.Image.SourceID.Int64, j.Image.SourceID.Valid = sp.SourceID, sp.SourceID != 0
	j.last, j.frames = sp.LastSourceID, sp.Frames
	return j, nil
}

// runVideo makes the file while the pictures arrive: all of them raw are most of a gigabyte.
func (j *Job) runVideo(ctx context.Context, client Client, st *store.Store, jobID int64, preview bool, onProgress func(mlx.Progress)) (*store.Image, error) {
	req := *j.Video
	stored, err := req.StoredJSON(j.Image.SourceID.Int64, j.last, j.pictures, j.videos, j.audios, j.frames)
	if err != nil {
		return nil, err
	}
	if preview {
		req.Preview, req.PreviewMaxSide = true, 256
	}
	var film *clip.Film
	var still []byte
	start := time.Now()
	v, err := client.GenerateVideo(ctx, req, onProgress, func(v *mlx.Video, n int, rgb []byte) (err error) {
		if n == 0 {
			if film, err = clip.NewFilm(v.Width, v.Height, v.FPS, clip.DefaultQP); err != nil {
				return err
			}
			if still, err = rgbPNG(rgb, v.Width, v.Height); err != nil {
				return err
			}
		}
		film.Add(rgb)
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	if film == nil {
		return nil, errors.New("the video has no pictures")
	}
	var sound *clip.FLAC
	if len(v.Sound) > 0 {
		if sound, err = clip.NewFLAC(v.Sound, v.Rate, v.Channels); err != nil {
			return nil, err
		}
	}
	var mp4 bytes.Buffer
	if err := film.WriteMP4(&mp4, sound); err != nil {
		return nil, err
	}
	img := j.Image
	img.Size = strconv.Itoa(v.Width) + "x" + strconv.Itoa(v.Height)
	img.Request, img.Duration = stored, time.Since(start)
	img.Length = time.Duration(v.Frames) * time.Second / time.Duration(v.FPS)
	if img.Settings, err = json.Marshal(VideoInfo{FPS: v.FPS, Frames: v.Frames, Sound: sound != nil}); err != nil {
		return nil, err
	}
	if jobID != 0 {
		img.JobID.Int64, img.JobID.Valid = jobID, true
	}
	if err := st.AddVideo(&img, mp4.Bytes(), still); err != nil {
		return nil, err
	}
	return &img, nil
}

// VideoInfo is what the settings of a stored video say about it.
type VideoInfo = store.ClipInfo

func rgbPNG(rgb []byte, w, h int) ([]byte, error) {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		copy(img.Pix[i*4:], rgb[i*3:i*3+3])
		img.Pix[i*4+3] = 255
	}
	var b bytes.Buffer
	err := png.Encode(&b, img)
	return b.Bytes(), err
}
