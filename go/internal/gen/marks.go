package gen

import (
	"errors"
	"fmt"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/store"
)

// CallNames are what the used sources are called, by their ids: their names in the text, such as <Picture 1>, or what a video that
// does not follow them does with them. Each kind has numbers of its own, in the order of the list, as the models count. They say it
// also of what the model does not take (CheckSources).
func CallNames(p config.Preset, media string, all store.Sources) map[int64]string {
	names := map[int64]string{}
	for i, x := range all.Pictures() {
		name := fmt.Sprintf("<Picture %d>", i+1)
		if media == store.MediaVideo && !TakesPictures(p) && i < 2 {
			name = [2]string{"Start", "End"}[i]
			if i == 0 && x.Empty() {
				name = "No start"
			}
		}
		names[x.ID] = name
	}
	for i, x := range all.As(store.AsVideo) {
		names[x.ID] = fmt.Sprintf("<Video %d>", i+1)
	}
	for i, x := range all.As(store.AsSound) {
		switch {
		case media == store.MediaMusic:
			names[x.ID] = "Cover"
		case media == store.MediaSpeech:
			names[x.ID] = "Voice"
		case !TakesPictures(p) && i == 0:
			names[x.ID] = "Sound"
		default:
			names[x.ID] = fmt.Sprintf("<Audio %d>", i+1)
		}
	}
	return names
}

// CheckSources tells what a model does not like about the sources that are marked. The marks are the same for all models, so
// nothing is left out silently: the user takes the mark away, or uses the source in another way.
func CheckSources(p config.Preset, media string, all store.Sources) error {
	pictures, videos, sounds := all.Pictures(), all.As(store.AsVideo), all.As(store.AsSound)
	switch media {
	case store.MediaImage:
		if err := CheckEdit(p, len(pictures)); err != nil {
			return err
		}
	case store.MediaSpeech:
		if len(sounds) > 0 && !Limits(p).Copies {
			return errors.New("this model cannot copy a voice: take Use from it in the source media, or choose another model")
		}
	case store.MediaMusic:
		if len(sounds) > 0 && !Limits(p).Covers {
			return errors.New("this model cannot make covers: take Use from the song in the source media, or choose ACE-Step")
		}
	case store.MediaVideo:
		if TakesPictures(p) {
			if err := CheckFollowed(p, len(pictures), len(videos), len(sounds)); err != nil {
				return err
			}
			break
		}
		name := "this model"
		if p.WorksLike() == config.LTX {
			name = "LTX"
		}
		switch {
		case len(videos) > 0:
			as := "Picture"
			if HasModes(p) {
				as = "Picture or Sound"
			}
			return fmt.Errorf("%s cannot follow a whole video: use it as %s", name, as)
		case len(pictures) > 2:
			return fmt.Errorf("%s takes only two pictures, Start and End, and %d are used: take the mark from the others", name, len(pictures))
		case len(sounds) > 0 && !HasModes(p):
			return fmt.Errorf("%s cannot make a video to a sound: take the mark from it", name)
		case len(sounds) > 1:
			return fmt.Errorf("%s makes a video to one sound, and %d are used: take the mark from the others", name, len(sounds))
		}
	}
	names := CallNames(p, media, all)
	for _, x := range all.Used() {
		if n := names[x.ID]; x.Empty() && n != "No start" {
			return fmt.Errorf("%s is still empty: drop something on it, or take the mark from it", n)
		}
	}
	return nil
}

// UseSources puts the sources that are marked into it, checked by CheckSources. Their frames are up to the caller.
func (sp *Spec) UseSources(p config.Preset, media string, all store.Sources) error {
	if err := CheckSources(p, media, all); err != nil {
		return err
	}
	ids := func(l store.Sources) (out []int64) {
		for _, x := range l {
			out = append(out, x.ID)
		}
		return out
	}
	pictures, videos, sounds := ids(all.Pictures()), ids(all.As(store.AsVideo)), ids(all.As(store.AsSound))
	switch {
	case media == store.MediaImage:
		if len(pictures) > 0 {
			sp.Origin, sp.SourceID = Edit, pictures[0]
		}
		if len(pictures) > 1 {
			sp.Pictures = pictures
		}
	case media != store.MediaVideo:
		if len(sounds) > 0 {
			sp.Voice, sp.SourceID, sp.Audios = "", sounds[0], sounds
		}
	case TakesPictures(p):
		sp.Pictures, sp.Videos, sp.Audios = pictures, videos, sounds
		if used := append(append([]int64{}, pictures...), videos...); len(used) > 0 {
			sp.SourceID = used[0]
		}
	default:
		if x := all.First(); x != nil {
			sp.SourceID = x.ID
		}
		if x := all.Last(); x != nil {
			sp.LastSourceID = x.ID
		}
		sp.Audios = sounds
	}
	return nil
}
