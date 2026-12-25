package config

import (
	"regexp"
	"slices"
)

// Family is what kind of model one is: what it takes, how it wants it, and so what is offered for it. mlx-serve does not
// tell that, so it is guessed from the id, and the user can set another one in the model preset.
type Family struct{ ID, Media, Name string }

const (
	QwenImage     = "qwen-image"
	Flux2         = "flux2"
	GeneralImage  = "general"
	LTX           = "ltx"
	MiniMaxFrames = "minimax-fl2va"
	MiniMaxRefs   = "minimax-ref2va"
	FastH3        = "fast-h3"
	StableAudio   = "stable-audio"
	AceStep       = "ace-step"
	AceMusic      = "ace-music"
	HeartMuLa     = "heartmula"
	YuE           = "yue"
	MiniMaxMusic  = "minimax-music"
	GeneralMusic  = "general-music"
	Kokoro        = "kokoro"
	QwenTTS       = "qwen-tts"
	MingTTS       = "ming-tts"
	GeneralSpeech = "general-speech"
)

// Families in the order of the list.
var Families = []Family{
	{QwenImage, Image, "Qwen-Image"},
	{Flux2, Image, "FLUX.2"},
	{GeneralImage, Image, "General"},
	{LTX, Video, "LTX"},
	{MiniMaxFrames, Video, "MiniMax-H3 FL2VA"},
	{MiniMaxRefs, Video, "MiniMax-H3 REF2VA"},
	{FastH3, Video, "FastH3"},
	{StableAudio, Audio, "Stable Audio"},
	{AceStep, Music, "ACE-Step"},
	{AceMusic, Music, "ACE-Music"},
	{HeartMuLa, Music, "HeartMuLa"},
	{YuE, Music, "YuE"},
	{MiniMaxMusic, Music, "MiniMax Music"},
	{GeneralMusic, Music, "General"},
	{Kokoro, Speech, "Kokoro"},
	{QwenTTS, Speech, "Qwen3-TTS"},
	{MingTTS, Speech, "Ming-tts"},
	{GeneralSpeech, Speech, "General"},
}

// familyIDs tell a family by the last part of an id, the first that fits.
var familyIDs = []struct {
	id string
	re *regexp.Regexp
}{
	{QwenImage, regexp.MustCompile(`(?i)qwen-?image[^/]*$`)},
	{Flux2, regexp.MustCompile(`(?i)flux\.?-?2[^/]*$`)},
	{FastH3, regexp.MustCompile(`(?i)(?:^|/)fast-?h3[^/]*$`)},
	{MiniMaxRefs, regexp.MustCompile(`(?i)(?:^|/)minimax-?h3-?ref[^/]*$`)},
	{AceStep, regexp.MustCompile(`(?i)(?:^|/)ace-?step[^/]*$`)},
	{AceMusic, regexp.MustCompile(`(?i)(?:^|/)ace-?music[^/]*$`)},
	{HeartMuLa, regexp.MustCompile(`(?i)(?:^|/)heartmula[^/]*$`)},
	{YuE, regexp.MustCompile(`(?i)(?:^|/)yue[^/]*$`)},
	{MiniMaxMusic, regexp.MustCompile(`(?i)(?:^|/)minimax-?music[^/]*$`)},
	{Kokoro, regexp.MustCompile(`(?i)(?:^|/)kokoro[^/]*$`)},
	{QwenTTS, regexp.MustCompile(`(?i)(?:^|/)qwen3-?tts[^/]*$`)},
	{MingTTS, regexp.MustCompile(`(?i)(?:^|/)ming[^/]*tts[^/]*$`)},
	{MiniMaxFrames, regexp.MustCompile(`(?i)(?:^|/)minimax-?h3[^/]*$`)},
}

// FamilyOf guesses it. An unknown video model is taken for an LTX, one for sounds for a Stable Audio.
func FamilyOf(media, model string) string {
	for _, f := range familyIDs {
		if IsFamily(media, f.id) && f.re.MatchString(model) {
			return f.id
		}
	}
	switch media {
	case Video:
		return LTX
	case Audio:
		return StableAudio
	case Music:
		return GeneralMusic
	case Speech:
		return GeneralSpeech
	}
	return GeneralImage
}

// IsFamily tells whether there is such a family for a media.
func IsFamily(media, id string) bool {
	return slices.ContainsFunc(Families, func(f Family) bool { return f.ID == id && f.Media == media })
}

// WorksLike is the family of the model.
func (p Preset) WorksLike() string {
	if IsFamily(p.Makes(), p.Family) {
		return p.Family
	}
	return FamilyOf(p.Makes(), p.Model)
}
