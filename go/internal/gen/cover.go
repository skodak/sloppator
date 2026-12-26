package gen

import (
	"encoding/base64"
	"errors"
	"time"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// What is sent of the old song. The model only gets its tune and how it is built from it, so mono of this rate is enough;
// more than that would be too big for a proxy such as mpd-llm.
const (
	coverRate  = 24000
	coverMost  = 240 // seconds
	coverLeast = 10  // of ACE-Step
)

// CoverSeconds is the length of a cover of a sound that long, 0 = it is too short for one.
func CoverSeconds(d time.Duration) int {
	if d < coverLeast*time.Second {
		return 0
	}
	return min(coverMost, int(d.Round(time.Second).Seconds()))
}

// cover makes the request of a song one of a cover: the same band and much of its tune, with the style and the lyrics of the text.
func (j *Job) cover(st *store.Store, p config.Preset, sp Spec) error {
	if !Limits(p).Covers {
		return errors.New("this model cannot make a cover: choose ACE-Step, or take Use from the old song")
	}
	pcm, rate, channels, err := readSound(st, sp.SourceID, j.Image.PromptID)
	if err != nil {
		return err
	}
	pcm = pcm[:min(len(pcm), coverMost*rate*2*channels)]
	if len(pcm) < coverLeast*rate*2*channels {
		return errors.New("a cover needs an old song of at least 10 seconds")
	}
	r := j.Sound
	r.Task, r.Strength = mlx.Cover, sp.Cover
	if r.Strength <= 0 || r.Strength > 1 {
		r.Strength = 1
	}
	r.Seconds = CoverSeconds(time.Duration(len(pcm)/2/channels) * time.Second / time.Duration(rate))
	r.SrcAudio = base64.StdEncoding.EncodeToString(clip.WAV(clip.Mono(pcm, rate, channels, coverRate), coverRate, 1))
	j.Image.SourceID.Int64, j.Image.SourceID.Valid = sp.SourceID, true
	return nil
}
