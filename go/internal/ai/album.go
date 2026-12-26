package ai

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// albumText is what the model is told of an album: never the words of the old song, as it would only write them again.
func albumText(sp Spec) string {
	style, parts := sp.Style, songParts(sp.BaseText)
	var b strings.Builder
	fmt.Fprintf(&b, "The style of their last song: %s\n\n", strings.Join(strings.Fields(style), " "))
	if len(parts) == 0 {
		b.WriteString("There are no parts, nobody sings.\n\n")
	} else {
		b.WriteString("The parts:\n" + strings.Join(parts, "\n") + "\n\n")
	}
	if sp.Request != "" {
		b.WriteString("The new song is about: " + sp.Request + "\n\n")
	}
	if sp.Turn != "" {
		b.WriteString("The new song sounds: " + sp.Turn + "\n\n")
	}
	if kind := musicKind(style); kind != "" {
		b.WriteString("Its style begins with these words, as it is the same band: " + kind + ",\n\n")
	}
	if len(sp.Others) > 0 {
		b.WriteString("The album has these songs already, by their first lines:\n- " + strings.Join(sp.Others, "\n- ") + "\n\n")
	}
	if len(parts) > 0 {
		b.WriteString("The language of the lyrics: " + sp.Language + "\n\n")
	}
	fmt.Fprintf(&b, "Write song number %d.", sp.Track)
	if len(parts) > 0 {
		names := make([]string, len(parts))
		for i, p := range parts {
			names[i] = p[:strings.IndexByte(p, ']')+1]
		}
		fmt.Fprintf(&b, " After the style it has exactly these parts, each one once, and ends then: %s.", strings.Join(names, " "))
	}
	return b.String()
}

// musicKind is what a style begins with, the kind of music without its speed, as that is another for each song; "" when it is not a list.
func musicKind(style string) string {
	kind, _, more := strings.Cut(strings.Join(strings.Fields(style), " "), ",")
	if !more || utf8.RuneCountInString(kind) > 60 {
		return ""
	}
	for _, speed := range []string{"very ", "slow ", "fast ", "medium ", "mid-tempo ", "uptempo ", "upbeat "} {
		if len(kind) > len(speed) && strings.EqualFold(kind[:len(speed)], speed) {
			kind = kind[len(speed):]
		}
	}
	return kind
}

// AlbumSong checks the answer for a song of an album and puts it in order: the style in one line, that of the old song where
// there is none and with its kind of music, and no more parts than asked for, as it is no longer than the old one.
func AlbumSong(sp Spec, style, lyrics string) (string, error) {
	if strings.TrimSpace(style) == "" {
		style = sp.Style
	}
	style = strings.Join(strings.Fields(style), " ")
	if kind := musicKind(sp.Style); !strings.Contains(strings.ToLower(style), strings.ToLower(kind)) {
		style = kind + ", " + style
	}
	most := len(songParts(sp.BaseText))
	if most == 0 {
		return style, nil
	}
	var lines []string
	n, words := 0, 0
	for l := range strings.SplitSeq(strings.TrimSpace(lyrics), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			if n++; n > most {
				break
			}
		} else if l != "" {
			words++
		}
		lines = append(lines, l)
	}
	if words == 0 {
		return "", errors.New("the chat model wrote no lyrics")
	}
	return style + "\n\n" + strings.TrimSpace(strings.Join(lines, "\n")), nil
}

// songParts are the parts of some lyrics without their words, such as "[verse] 4 lines, 8 words".
func songParts(lyrics string) (out []string) {
	name, lines, words := "", 0, 0
	end := func() {
		if name != "" && lines > 0 {
			out = append(out, fmt.Sprintf("%s %d lines, %d words", name, lines, words))
		}
		lines, words = 0, 0
	}
	for l := range strings.SplitSeq(lyrics, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == "":
		case l[0] == '[':
			end()
			name, _, _ = strings.Cut(l, "]")
			name += "]"
		default:
			lines++
			words = max(words, len(strings.Fields(l)), utf8.RuneCountInString(l)/8) // Japanese and Chinese have no spaces
		}
	}
	end()
	return out
}
