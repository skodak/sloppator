package gen

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// What the models that follow the source media take, by the source of mlx-serve: the MiniMax models are never run, as their
// license forbids the use where Sloppator is made.
const (
	maxPictures  = 9
	maxVideos    = 3
	maxAudios    = 3
	maxFollowed  = 12
	leastFollows = 5 // frames of a video
	followedFPS  = 24
)

// TakesPictures tells whether a video model follows all sources that are marked, <Picture 1>, <Video 1> and so on in the
// text, and has not one to begin and one to end with.
func TakesPictures(p config.Preset) bool {
	return p.WorksLike() == config.MiniMaxRefs || p.WorksLike() == config.FastH3
}

// CheckFollowed tells what is wrong with a number of pictures, whole videos and sounds for such a model.
func CheckFollowed(p config.Preset, pictures, videos, audios int) error {
	switch {
	case pictures+videos == 0 && (audios > 0 || p.WorksLike() == config.FastH3):
		return errors.New("this model makes videos only from pictures and videos: add one to the source media, or mark one there; it is <Picture 1> or <Video 1> in the text")
	case pictures > maxPictures:
		return fmt.Errorf("this model takes %d pictures at most: take the mark from the others", maxPictures)
	case videos > maxVideos:
		return fmt.Errorf("this model takes %d videos at most: take the mark from the others, or use one as a picture", maxVideos)
	case audios > maxAudios:
		return fmt.Errorf("this model takes %d sounds at most: take the mark from the others", maxAudios)
	case pictures+videos+audios > maxFollowed:
		return fmt.Errorf("this model takes %d pictures, videos and sounds at most: take the mark from the others", maxFollowed)
	}
	return nil
}

// readSound is the sound of a source: one, or that of a video.
func readSound(st *store.Store, id, promptID int64) (pcm []byte, rate, channels int, err error) {
	x, err := st.Source(id)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("source sound #%d: %w", id, err)
	}
	if x.PromptID != promptID {
		return nil, 0, 0, errors.New("the source sound belongs to another prompt")
	}
	if !x.Audio() {
		c, err := readClip(st, id, promptID)
		if err != nil {
			return nil, 0, 0, err
		}
		return c.Sound, c.Rate, c.Channels, nil
	}
	b, err := os.ReadFile(filepath.Join(st.Dir, filepath.FromSlash(x.File)))
	if err != nil {
		return nil, 0, 0, err
	}
	return clip.ReadFLAC(b)
}

// soundtrack is the sound of a source for LTX to make a video of so many frames to: exactly as long, with silence at the end, so
// that nobody goes on talking there.
func soundtrack(st *store.Store, id, promptID int64, frames int) (string, error) {
	pcm, rate, channels, err := readSound(st, id, promptID)
	if err != nil {
		return "", err
	}
	if len(pcm) == 0 {
		return "", errors.New("the source video has no sound")
	}
	out := make([]byte, frames*rate/videoFPS*2*channels)
	copy(out, pcm)
	return base64.StdEncoding.EncodeToString(clip.WAV(out, rate, channels)), nil
}

func readClip(st *store.Store, id, promptID int64) (*clip.Clip, error) {
	x, err := st.Source(id)
	if err != nil {
		return nil, fmt.Errorf("source video #%d: %w", id, err)
	}
	if x.PromptID != promptID || !x.Video() {
		return nil, errors.New("the source video belongs to another prompt")
	}
	b, err := os.ReadFile(filepath.Join(st.Dir, filepath.FromSlash(x.File)))
	if err != nil {
		return nil, err
	}
	return clip.Read(b)
}

// followedAudio is the sound of a source as the model gets it, no longer than the new video of so many frames.
func followedAudio(st *store.Store, id, promptID int64, frames int) (string, error) {
	pcm, rate, channels, err := readSound(st, id, promptID)
	if err != nil {
		return "", err
	}
	if len(pcm) == 0 {
		return "", errors.New("a source video used as audio has no sound")
	}
	end := min(len(pcm), frames*rate/followedFPS*2*channels)
	return base64.StdEncoding.EncodeToString(clip.WAV(pcm[:end], rate, channels)), nil
}

// followedVideo is a whole source video as the model gets it: the pictures of its beginning, as many as the new video of most frames can use.
// Its sound is left out: mlx-serve would give it the next number of the sounds, and those are for sources used as sounds.
func followedVideo(st *store.Store, id, promptID int64, most int) (v mlx.RefVideo, err error) {
	c, err := readClip(st, id, promptID)
	if err != nil {
		return v, err
	}
	// Made with another rate, frames come twice or are left out. The model takes 17n+5.
	n := min(most, (len(c.Frames)*followedFPS+c.FPS-1)/c.FPS)
	if n < leastFollows {
		return v, fmt.Errorf("a source video needs at least %d frames", leastFollows)
	}
	n -= (n - leastFollows) % 17
	v.Frames = make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	free := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i := range n {
		free <- struct{}{}
		wg.Go(func() {
			defer func() { <-free }()
			m, err := c.Picture(i*c.FPS/followedFPS + 1)
			if err == nil {
				var b bytes.Buffer
				err = jpeg.Encode(&b, m, &jpeg.Options{Quality: 95})
				v.Frames[i] = base64.StdEncoding.EncodeToString(b.Bytes())
			}
			errs[i] = err
		})
	}
	wg.Wait()
	return v, errors.Join(errs...)
}
