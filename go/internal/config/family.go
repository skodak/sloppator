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
	{MiniMaxFrames, regexp.MustCompile(`(?i)(?:^|/)minimax-?h3[^/]*$`)},
}

// FamilyOf guesses it. An unknown video model is taken for an LTX.
func FamilyOf(media, model string) string {
	for _, f := range familyIDs {
		if IsFamily(media, f.id) && f.re.MatchString(model) {
			return f.id
		}
	}
	if media == Video {
		return LTX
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
