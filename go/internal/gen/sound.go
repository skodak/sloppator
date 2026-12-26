package gen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// SoundLimits is what a model for sounds takes, as mlx-serve checks it.
type SoundLimits struct {
	Least, Most int  // seconds
	Default     int  // where none were chosen
	NeedsLyrics bool // it only sings
	Ends        bool // the seconds are only the most: the song ends by itself
	NoSteps     bool // it has its own number of them
	NoLength    bool // the text decides
	Copies      bool // it can copy a voice
	Covers      bool // it can make a cover of an old song
}

func Limits(p config.Preset) SoundLimits {
	switch p.WorksLike() {
	case config.StableAudio:
		return SoundLimits{Least: 1, Most: 120, Default: 10}
	case config.AceStep:
		return SoundLimits{Least: 10, Most: 600, Default: 60, NoSteps: true, Covers: true}
	case config.AceMusic:
		return SoundLimits{Least: 5, Most: 600, Default: 60}
	case config.HeartMuLa, config.YuE:
		return SoundLimits{Least: 5, Most: 360, Default: 120, NeedsLyrics: true, Ends: true}
	case config.MiniMaxMusic:
		return SoundLimits{Least: 1, Most: 360, Default: 120, Ends: true}
	}
	if p.Makes() == config.Speech {
		return SoundLimits{NoSteps: true, NoLength: true, Copies: p.WorksLike() != config.Kokoro}
	}
	return SoundLimits{Least: 1, Most: 600, Default: 60}
}

// Seconds are the lengths to choose from.
func (l SoundLimits) Seconds() (out []int) {
	for _, n := range []int{1, 2, 3, 5, 7, 10, 15, 20, 30, 45, 60, 90, 120, 180, 240, 300, 360, 480, 600} {
		if n >= l.Least && n <= l.Most && (l.Most <= 120 || n >= 10) {
			out = append(out, n)
		}
	}
	return out
}

var ErrNoStyle = errors.New("the style is missing: write what kind of music it is above the lyrics")

// SplitSong cuts the text of a song in two, as the models want it: the lyrics begin with the first line that starts with a [, such as
// [verse], and what is above is the style. Only the empty lines between them are left out. Without such a line nobody sings.
// The page says how many lines there are to sing by the same rule (editor.js).
func SplitSong(text string) (style, lyrics string) {
	for at := 0; at < len(text); {
		line, _, _ := strings.Cut(text[at:], "\n")
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "[") {
			style = text[:at]
			for {
				i := strings.LastIndexByte(style, '\n')
				if i < 0 || strings.TrimSpace(style[i:]) != "" {
					return style, text[at:]
				}
				style = style[:i]
			}
		}
		at += len(line) + 1
	}
	return text, ""
}

// SongSeconds is a length with room for all the lyrics, for where nobody chooses one: about 4 seconds for each line, and some
// for the music before and after.
func SongSeconds(p config.Preset, lyrics string) int {
	l, need := Limits(p), 15
	for line := range strings.SplitSeq(lyrics, "\n") {
		if line = strings.TrimSpace(line); line != "" && line[0] != '[' {
			need += 4
		}
	}
	all := l.Seconds()
	for _, n := range all {
		if n >= max(need, l.Default) {
			return n
		}
	}
	return all[len(all)-1]
}

// CheckSound tells what is wrong with a length, or with lyrics that are missing.
func CheckSound(p config.Preset, seconds int, lyrics string) error {
	l := Limits(p)
	if l.NoLength {
		return nil
	}
	if seconds < l.Least || seconds > l.Most {
		return fmt.Errorf("this model makes %d to %d seconds", l.Least, l.Most)
	}
	if l.NeedsLyrics && strings.TrimSpace(lyrics) == "" {
		return errors.New("this model always sings: write the lyrics below the style, with [verse] above them, or choose an ACE model for music without singing")
	}
	return nil
}

func prepareSound(cfg *config.Config, st *store.Store, sp Spec, media string, v store.Revision) (*Job, error) {
	if sp.Origin != "" && sp.Origin != Generate {
		return nil, errors.New("a sound can only be made from its text")
	}
	if strings.TrimSpace(v.Text) == "" {
		return nil, ErrNoText
	}
	preset, err := cfg.Preset(media, sp.PresetName)
	if err != nil {
		return nil, err
	}
	if preset, err = sp.Override.Apply(preset); err != nil {
		return nil, err
	}
	seconds := sp.Seconds
	if seconds == 0 {
		seconds = Limits(preset).Default
	}
	text, lyrics := v.Text, ""
	if media == config.Music {
		if text, lyrics = SplitSong(text); strings.TrimSpace(text) == "" {
			return nil, ErrNoStyle
		}
	}
	if err := CheckSound(preset, seconds, lyrics); err != nil {
		return nil, err
	}
	seed := RandomSeed()
	if sp.Seed != nil {
		seed = *sp.Seed
	}
	j := &Job{
		Sound: &mlx.SoundRequest{Model: preset.Model, Prompt: text, Seconds: seconds, Seed: seed},
		Image: store.Image{Media: media, PromptID: v.PromptID, RevisionID: v.ID, Origin: Generate, Endpoint: cfg.Endpoint, Prompt: v.Text,
			PresetName: sp.PresetName, Model: preset.Model, Seed: seed},
	}
	if !Limits(preset).NoSteps {
		j.Sound.Steps, j.Image.Steps = preset.Steps, preset.Steps
	}
	if media == config.Speech {
		return j, j.speak(st, preset, sp)
	}
	if media == config.Music {
		j.Sound.Kind = mlx.KindMusic
		if lyrics == "" {
			j.Sound.Instrumental = true
		} else {
			j.Sound.Lyrics = lyrics
			if preset.HasLanguage() {
				j.Sound.Language = preset.Language
			}
		}
		if sp.SourceID != 0 {
			return j, j.cover(st, preset, sp)
		}
	}
	return j, nil
}

// SoundInfo is what the settings of a stored sound say about it.
type SoundInfo struct {
	Rate     int `json:"rate"`
	Channels int `json:"channels"`
}

func (j *Job) runSound(ctx context.Context, client Client, st *store.Store, jobID int64, onProgress func(mlx.Progress)) (*store.Image, error) {
	stored, err := j.Sound.StoredJSON(j.Image.SourceID.Int64)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	wav, err := client.GenerateSound(ctx, *j.Sound, onProgress)
	if err != nil {
		return nil, err
	}
	pcm, rate, channels, err := clip.ReadWAV(wav)
	if err != nil {
		return nil, err
	}
	flac, err := clip.NewFLAC(pcm, rate, channels)
	if err != nil {
		return nil, err
	}
	var wave bytes.Buffer
	if err := png.Encode(&wave, clip.Waveform(pcm, channels)); err != nil {
		return nil, err
	}
	img := j.Image
	img.Request, img.Duration = stored, time.Since(start)
	img.Length = time.Duration(flac.Samples) * time.Second / time.Duration(rate)
	if img.Settings, err = json.Marshal(SoundInfo{Rate: rate, Channels: channels}); err != nil {
		return nil, err
	}
	if jobID != 0 {
		img.JobID.Int64, img.JobID.Valid = jobID, true
	}
	if err := st.AddSound(&img, flac.File(), wave.Bytes()); err != nil {
		return nil, err
	}
	return &img, nil
}
