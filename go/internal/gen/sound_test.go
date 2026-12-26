package gen

import (
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/config"
)

func TestSplitSong(t *testing.T) {
	for _, x := range []struct{ text, style, lyrics string }{
		{"polka", "polka", ""},
		{"polka\n\n[verse]\nLa\n\n[chorus]\nLo\n", "polka", "[verse]\nLa\n\n[chorus]\nLo\n"},
		{"slow \n\nsad [very]\n \t\n  [verse]\nLa", "slow \n\nsad [very]", "  [verse]\nLa"},
		{"[verse]\nLa", "", "[verse]\nLa"},
		{"\n\n[verse]", "", "[verse]"},
		{"polka\n", "polka\n", ""},
		{"", "", ""},
	} {
		if style, lyrics := SplitSong(x.text); style != x.style || lyrics != x.lyrics {
			t.Errorf("%q: %q %q", x.text, style, lyrics)
		}
	}
}

func TestSongSeconds(t *testing.T) {
	ace := config.Preset{Media: config.Music, Model: "x/ACE-Step-1.5"}
	short, long := SongSeconds(ace, "[verse]\nLa\n\nLo"), SongSeconds(ace, "[verse]\n"+strings.Repeat("La la\n", 38))
	if short != Limits(ace).Default || long < 38*4 || long > 240 || CheckSound(ace, long, "") != nil {
		t.Error(short, long)
	}
	if n := SongSeconds(ace, strings.Repeat("La\n", 5000)); n != 600 {
		t.Error(n)
	}
}
