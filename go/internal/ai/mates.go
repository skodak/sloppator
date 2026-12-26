package ai

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/skodak/sloppator/go/internal/safefile"
)

// Mate is somebody to talk to in a chat: how the model talks and what it is good at. The regulars
// are built in, the user's own ones are files in the stash. A chat knows only the ID.
type Mate struct {
	ID      string // a short word of a regular, else a UUIDv7, the name of the file
	Name    string
	Line    string // what he is good for, in a few words: for people, the model does not get it
	Text    string // what the model is told, "" = nothing at all, see Raw
	Regular bool
}

// The IDs of the regulars, in the order of their cards: a new one goes before the Support guy, who is the last.
const (
	Bloke      = "bloke" // the default, who also takes over the chats of one that is gone
	supportGuy = "support"
	VideoGuy   = "video"
	Composer   = "composer"
)

var regularIDs = []string{Bloke, "racer", "bro", VideoGuy, Composer, supportGuy}

var regulars = func() (out []Mate) {
	for _, id := range regularIDs {
		b, err := defaults.ReadFile("instructions/regulars/" + id + ".md")
		if err != nil {
			panic(err)
		}
		m := parseMate(id, string(b))
		m.Regular = true
		out = append(out, m)
	}
	return out
}()

// Regulars are the built-in ones.
func Regulars() []Mate { return slices.Clone(regulars) }

// Raw tells whether the model gets only the conversation, without any instructions: to see what it does by itself.
func (m Mate) Raw() bool { return strings.TrimSpace(m.Text) == "" }

// Support tells whether he is there for technical support, by his name.
func (m Mate) Support() bool { return strings.Contains(strings.ToLower(m.Name), "support") }

// Videos tells whether the prompts he writes are for videos, likewise.
func (m Mate) Videos() bool { return strings.Contains(strings.ToLower(m.Name), "video") }

// Songs tells whether he writes songs, likewise.
func (m Mate) Songs() bool { return strings.Contains(strings.ToLower(m.Name), "composer") }

// Template tells whether a new mate can begin as a copy: not of the Support guy, whose text is mostly the
// guide to this version.
func (m Mate) Template() bool { return m.ID != supportGuy }

// parseMate reads "# Name", "> line" (may be missing), an empty line and the text.
func parseMate(id, s string) Mate {
	m := Mate{ID: id, Text: strings.ReplaceAll(s, "\r\n", "\n")}
	if after, ok := strings.CutPrefix(m.Text, "# "); ok {
		m.Name, m.Text, _ = strings.Cut(after, "\n")
		if after, ok := strings.CutPrefix(m.Text, "> "); ok {
			m.Line, m.Text, _ = strings.Cut(after, "\n")
		}
	}
	m.Name, m.Line = cmp.Or(strings.TrimSpace(m.Name), "No name"), strings.TrimSpace(m.Line)
	m.Text = strings.Trim(m.Text, "\n")
	return m
}

func matesDir(instrDir string) string { return filepath.Join(filepath.Dir(instrDir), "mates") }

func mateFile(instrDir, id string) (string, error) {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return "", errors.New("there is no such mate")
	}
	return filepath.Join(matesDir(instrDir), id+".md"), nil
}

func ownMate(instrDir, id string) (Mate, bool) {
	file, err := mateFile(instrDir, id)
	if err != nil {
		return Mate{}, false
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return Mate{}, false
	}
	return parseMate(id, string(b)), true
}

// Mates are the user's own ones, in the order they were made.
func Mates(instrDir string) []Mate {
	var out []Mate
	files, _ := os.ReadDir(matesDir(instrDir)) // by name, and so by time
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".md")
		if !ok {
			continue
		}
		if m, ok := ownMate(instrDir, id); ok {
			out = append(out, m)
		}
	}
	return out
}

// FindMate looks for one by ID. Chats from before the IDs have the name of a regular.
func FindMate(instrDir, id string) (Mate, bool) {
	for _, m := range regulars {
		if m.ID == id || m.Name == id {
			return m, true
		}
	}
	return ownMate(instrDir, id)
}

// MateOf is who answers in a chat: the bloke when the one it began with is gone.
func MateOf(instrDir, id string) Mate {
	if m, ok := FindMate(instrDir, id); ok {
		return m
	}
	return regulars[0]
}

const (
	maxMateName = 64
	maxMateLine = 120
	maxMateText = 100_000
)

// SaveMate writes one of the user's own, a new one without ID, and returns the ID.
func SaveMate(instrDir string, m Mate) (string, error) {
	m.Name, m.Line = strings.Join(strings.Fields(m.Name), " "), strings.Join(strings.Fields(m.Line), " ")
	m.Text = strings.Trim(strings.ReplaceAll(m.Text, "\r\n", "\n"), "\n")
	switch {
	case m.Name == "":
		return "", errors.New("give your mate a name")
	case utf8.RuneCountInString(m.Name) > maxMateName:
		return "", errors.New("the name is too long, 64 characters at most")
	case utf8.RuneCountInString(m.Line) > maxMateLine:
		return "", errors.New("the line for the card is too long, 120 characters at most")
	case m.Text == MateSkeleton:
		return "", errors.New("write who it is, or empty the text for the raw model")
	case len(m.Text) > maxMateText:
		return "", errors.New("the text is too long")
	}
	if m.ID == "" {
		u, err := uuid.NewV7()
		if err != nil {
			return "", err
		}
		m.ID = u.String()
	}
	file, err := mateFile(instrDir, m.ID)
	if err != nil {
		return "", err
	}
	s := "# " + m.Name + "\n"
	if m.Line != "" {
		s += "> " + m.Line + "\n"
	}
	if err := os.MkdirAll(matesDir(instrDir), 0o700); err != nil {
		return "", err
	}
	return m.ID, safefile.Write(file, []byte(s+"\n"+m.Text+"\n"))
}

// DeleteMate removes one of the user's own and returns it, for Undo.
func DeleteMate(instrDir, id string) (Mate, error) {
	m, ok := ownMate(instrDir, id)
	if !ok {
		return Mate{}, errors.New("your mate is gone already")
	}
	file, _ := mateFile(instrDir, id)
	return m, os.Remove(file)
}

// MateSkeleton is what the text of a new one begins with.
const MateSkeleton = `You are [name], [age, where from, what you do all day]. You talk [fast or slowly, with which words].

You know everything about [one thing], and you have strong opinions:
- [what is right]
- [what is wrong]

Your answers are [short or long]. For example, asked [a question], you say:
"[the answer, just as you would say it]"

When they ask how to do something in Sloppator or mlx-serve, do not guess: send them to the Support guy, "+ New chat" at the top left and then his card.`
