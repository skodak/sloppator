// Package ai runs the chat model jobs: write a prompt from an idea, improve a
// prompt as asked, describe an image as a prompt, answer a chat. Every call is
// stateless: an instruction file as the system message, first and always the
// same for mlx-serve's prefix cache, then the request.
package ai

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/pic"
)

const (
	Write    = "write"
	Improve  = "improve"
	Describe = "describe"
	// Chat is a message of a chat: the answer becomes the chat's next message.
	Chat = "chat"
	// Album is one song of an album (album.go): the answer becomes a revision, and that a song.
	Album = "album"
)

// The instruction files of Write and Improve for prompts that edit an image, and for songs.
const (
	edit = "edit"
	song = "song"
)

// What a chat is told only by some: show, to answer "what does it look like?" with an image
// prompt (not by who gives support or makes videos or songs), and video and music, to send people to the Video guy
// and the Composer guy.
const (
	show  = "show"
	video = "video"
	music = "music"
)

// Spec is a chat job's parameters (jobs.params).
type Spec struct {
	Task     string `json:"task"`
	Request  string `json:"request,omitempty"`
	BaseText string `json:"base,omitempty"` // write/improve: the editor text asked about
	// Edit: the text is an instruction to change an image, and SourceID is that image,
	// to look at if the model can; Pictures are all, if there are several.
	Edit     bool          `json:"edit,omitempty"`
	PartID   int64         `json:"part_id,omitempty"` // of the prompt of the job (store.PartID); old jobs have none, from when there was only one
	SourceID int64         `json:"source_id,omitempty"`
	Pictures []int64       `json:"picture_source_ids,omitempty"`
	Frames   map[int64]int `json:"frames,omitempty"` // of the videos among them
	Song     bool          `json:"song,omitempty"`   // the text is a song: style and lyrics
	Family   string        `json:"family,omitempty"` // of the music model selected, see songFiles
	ImageID  int64         `json:"drip_id,omitempty"`
	Upload   string        `json:"upload,omitempty"` // file name in <data>/uploads
	// UploadName is the uploaded file's own name, for the revision note.
	UploadName string `json:"upload_name,omitempty"`
	ChatID     int64  `json:"chat_id,omitempty"` // Chat: the chat to answer
	// Album: BaseText are the lyrics of the old song, of which the model only gets how long they are, and Others the first
	// lines of the songs that are there, known only when it is asked.
	Style    string   `json:"style,omitempty"`
	Language string   `json:"language,omitempty"` // for people
	Track    int      `json:"track,omitempty"`    // from 1
	Tracks   int      `json:"tracks,omitempty"`
	Turn     string   `json:"turn,omitempty"` // how this one is to sound
	Others   []string `json:"-"`
}

// Valid reports whether the spec names a known task with what it needs.
func (sp Spec) Valid() error {
	switch sp.Task {
	case Write:
		if strings.TrimSpace(sp.Request) == "" && strings.TrimSpace(sp.BaseText) == "" {
			return errors.New("type an idea for the AI to write about")
		}
	case Improve:
		if strings.TrimSpace(sp.Request) == "" {
			return errors.New("type what the AI should change")
		}
	case Describe:
		if sp.ImageID == 0 && sp.Upload == "" {
			return errors.New("no image to describe")
		}
	case Chat:
		if sp.ChatID == 0 {
			return errors.New("no chat to answer")
		}
	case Album:
		if strings.TrimSpace(sp.Style) == "" || sp.Track < 1 {
			return errors.New("no song to make an album of")
		}
	default:
		return fmt.Errorf("unknown AI task %q", sp.Task)
	}
	return nil
}

// Client is the mlx-serve chat API.
type Client interface {
	Chat(ctx context.Context, req mlx.ChatRequest, onDelta func(text string)) (string, error)
}

//go:embed instructions/*.md instructions/regulars/*.md
var defaults embed.FS

// InstructionsDir is where the user's own instruction files live: one
// there replaces the built-in file of its name. None are written by Sloppator,
// so improvements of the built-in ones reach every stash.
func InstructionsDir(configDir string) string { return filepath.Join(configDir, "instructions") }

// InstructionFile is one of the instruction files, for About.
type InstructionFile struct {
	Name, For string
	Own       bool // a file in the stash replaces the built-in one
}

// InstructionFiles lists the instruction files, and which of them dir replaces.
func InstructionFiles(dir string) []InstructionFile {
	var out []InstructionFile
	for _, f := range []InstructionFile{{Name: Write, For: "Ask AI with an empty editor"}, {Name: Improve, For: "Ask AI about a prompt"},
		{Name: Describe, For: "Describe image"}, {Name: edit, For: "Ask AI in an edit"}, {Name: song, For: "Ask AI in a music prompt"}, {Name: songFiles[config.HeartMuLa], For: "Ask AI in a music prompt with HeartMuLa"}, {Name: songFiles[config.YuE], For: "Ask AI in a music prompt with YuE2"}, {Name: Album, For: "The new album on the radio"}, {Name: Chat, For: "Chats"}, {Name: show, For: "Chats without support, video or composer in the name: what things look like"},
		{Name: video, For: "Chats without video in the name: where to ask for video prompts"},
		{Name: music, For: "Chats without composer in the name: where to ask for songs"}} {
		b, err := os.ReadFile(filepath.Join(dir, f.Name+".md"))
		f.Name += ".md"
		f.Own = err == nil && len(bytes.TrimSpace(b)) > 0
		out = append(out, f)
	}
	return out
}

// Instructions reads the user's instruction file of a task, else the built-in
// one; read on every call so edits apply at once.
func Instructions(dir, task string) string {
	if b, err := os.ReadFile(filepath.Join(dir, task+".md")); err == nil && len(bytes.TrimSpace(b)) > 0 {
		return string(b)
	}
	b, _ := defaults.ReadFile("instructions/" + task + ".md")
	return string(b)
}

// songFiles are the instructions for the music models that want the style in another form than the others, by family.
var songFiles = map[string]string{config.HeartMuLa: "song-heartmula", config.YuE: "song-yue"}

// songInstructions are those for a music model. They are whole files, not additions: told one thing in one place and
// another in the next, small models do the first. A song.md of the user is for all models that have no own file there.
func songInstructions(dir, family string) string {
	task := songFiles[family]
	if task == "" || !ownFile(dir, task) && ownFile(dir, song) {
		task = song
	}
	return Instructions(dir, task)
}

func ownFile(dir, task string) bool {
	b, err := os.ReadFile(filepath.Join(dir, task+".md"))
	return err == nil && len(bytes.TrimSpace(b)) > 0
}

// Messages builds the chat messages for a spec. imgs are the image to
// describe or those to edit as data: URLs.
func Messages(system string, sp Spec, imgs []string) []mlx.ChatMessage {
	msgs := []mlx.ChatMessage{{Role: "system", Content: system}}
	if sp.Edit && sp.Task != Describe {
		text := "Write the instruction for this change:\n\n"
		if sp.Task == Improve {
			text = "Current instruction:\n<<<\n" + sp.BaseText + "\n>>>\n\nChange: "
		}
		text += strings.TrimSpace(sp.Request)
		n := len(sp.Pictures)
		if n > 1 {
			text = fmt.Sprintf("There are %d pictures, <Picture 1> to <Picture %d>.\n\n", n, n) + text
		}
		if len(imgs) == 0 {
			return append(msgs, mlx.ChatMessage{Role: "user", Content: text})
		}
		var parts []mlx.ContentPart
		for i, img := range imgs {
			if n > 1 {
				parts = append(parts, mlx.ContentPart{Type: "text", Text: fmt.Sprintf("<Picture %d>:", i+1)})
			}
			parts = append(parts, mlx.ContentPart{Type: "image_url", ImageURL: &mlx.ImageURL{URL: img}})
		}
		return append(msgs, mlx.ChatMessage{Role: "user", Content: append(parts, mlx.ContentPart{Type: "text", Text: text})})
	}
	switch sp.Task {
	case Write:
		var b strings.Builder
		if sp.Song {
			b.WriteString("Write the song for this idea:\n\n")
		} else {
			b.WriteString("Write the image prompt for this idea:\n\n")
		}
		if r := strings.TrimSpace(sp.Request); r != "" {
			b.WriteString(r)
		} else {
			b.WriteString(strings.TrimSpace(sp.BaseText))
		}
		msgs = append(msgs, mlx.ChatMessage{Role: "user", Content: b.String()})
	case Improve:
		what := "prompt"
		if sp.Song {
			what = "song"
		}
		msgs = append(msgs, mlx.ChatMessage{Role: "user", Content: "Current " + what + ":\n<<<\n" + sp.BaseText +
			"\n>>>\n\nChange: " + strings.TrimSpace(sp.Request)})
	case Album:
		msgs = append(msgs, mlx.ChatMessage{Role: "user", Content: albumText(sp)})
	case Describe:
		text := "Write the prompt for this image."
		if r := strings.TrimSpace(sp.Request); r != "" {
			text += "\n\nAlso: " + r
		}
		msgs = append(msgs, mlx.ChatMessage{Role: "user", Content: []mlx.ContentPart{
			{Type: "text", Text: text},
			{Type: "image_url", ImageURL: &mlx.ImageURL{URL: imgs[0]}},
		}})
	}
	return msgs
}

// Run sends one job, all but a chat, and returns the cleaned answer. imgs are the images
// for describe or edit (data: URLs, see ImageDataURL). req has the model and its settings.
func Run(ctx context.Context, c Client, req mlx.ChatRequest, instrDir string, sp Spec, imgs []string, onDelta func(string)) (string, error) {
	if err := sp.Valid(); err != nil {
		return "", err
	}
	task := sp.Task
	if sp.Edit && task != Describe {
		task = edit
	} else if sp.Song {
		task = song
	}
	system := Instructions(instrDir, task)
	if task == song {
		system = songInstructions(instrDir, sp.Family)
	}
	req.Messages = Messages(system, sp, imgs)
	req.MaxTokens = 2048
	if req.EnableThinking {
		req.MaxTokens = 16384 // the thoughts count too
	}
	text, err := c.Chat(ctx, req, onDelta)
	if err != nil {
		return "", err
	}
	text = Clean(text)
	if text == "" {
		return "", errors.New("the model answered with no text")
	}
	return text, nil
}

// Turn is one message of a chat, as stored.
type Turn struct {
	Role string // "user" or "assistant"
	Text string
}

// About is what Sloppator adds after the chat instructions, also the user's own: the
// facts of this chat model, which a file cannot know. server is the owned_by of the
// model ("" = unknown); only mlx-serve is named, as other servers put an organisation
// there. place is from mlx.Place. Last, so that the fixed part comes first for the
// prefix cache.
func About(model, server, place string) string {
	s := "You are the model " + model
	if server == "mlx-serve" {
		s += ", served by mlx-serve"
	}
	switch place {
	case mlx.ThisComputer:
		return s + ", on the user's own computer. Nothing said here leaves it."
	case mlx.LocalNetwork:
		return s + ", on another computer in the user's local network. Nothing said here leaves that network."
	}
	return s + ", on a server on the internet: all that is said here goes there."
}

// chatSystem is all that a chat is told before the conversation.
func chatSystem(instrDir string, mate Mate, about string) string {
	system := strings.TrimRight(Instructions(instrDir, Chat), "\n") + "\n\n"
	if !mate.Videos() {
		if !mate.Support() && !mate.Songs() {
			system += strings.TrimRight(Instructions(instrDir, show), "\n") + "\n\n"
		}
		system += strings.TrimRight(Instructions(instrDir, video), "\n") + "\n\n"
	}
	if !mate.Songs() {
		system += strings.TrimRight(Instructions(instrDir, music), "\n") + "\n\n"
	}
	return system + mate.Text + "\n\n" + about
}

// RunChat answers a chat: its instructions, the text of the mate and about first, then the whole
// conversation, which is all that a raw mate sends. The answer is only trimmed.
func RunChat(ctx context.Context, c Client, req mlx.ChatRequest, instrDir string, mate Mate, about string, turns []Turn, onDelta func(string)) (string, error) {
	if len(turns) == 0 || turns[len(turns)-1].Role != "user" {
		return "", errors.New("there is no question to answer")
	}
	req.Messages = nil
	if !mate.Raw() {
		req.Messages = []mlx.ChatMessage{{Role: "system", Content: chatSystem(instrDir, mate, about)}}
	}
	if turns[0].Role != "user" { // begun by "Let's discuss this"; some models refuse a talk they began
		req.Messages = append(req.Messages, mlx.ChatMessage{Role: "user", Content: "Let's discuss my prompt."})
	}
	for _, t := range turns {
		req.Messages = append(req.Messages, mlx.ChatMessage{Role: t.Role, Content: t.Text})
	}
	req.MaxTokens = 4096
	if req.EnableThinking {
		req.MaxTokens = 16384 // the thoughts count too
	}
	text, err := c.Chat(ctx, req, onDelta)
	if err != nil {
		return "", err
	}
	if text = strings.TrimSpace(text); text == "" {
		return "", errors.New("the model answered with no text")
	}
	return text, nil
}

// Clean strips what models wrap answers in despite the instructions: a
// code fence, a "Prompt:" label, quotes around the whole text.
func Clean(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```")
		if i := strings.IndexByte(s, '\n'); i >= 0 && !strings.Contains(s[:i], " ") {
			s = s[i+1:] // a language tag
		}
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "```"))
	}
	// A stray fence at the end (small models), and the <<< >>> the
	// question marks the current prompt with, echoed back.
	s = strings.TrimSpace(strings.TrimSuffix(s, "```"))
	s = strings.TrimSpace(strings.TrimPrefix(s, "<<<"))
	s = strings.TrimSpace(strings.TrimSuffix(s, ">>>"))
	for _, label := range []string{"Prompt:", "**Prompt:**", "Image prompt:", "Instruction:", "**Instruction:**", "Song:", "**Song:**", "Style:", "**Style:**"} {
		if len(s) > len(label) && strings.EqualFold(s[:len(label)], label) {
			s = strings.TrimSpace(s[len(label):])
		}
	}
	for _, q := range [][2]string{{`"`, `"`}, {"“", "”"}} {
		if strings.HasPrefix(s, q[0]) && strings.HasSuffix(s, q[1]) && len(s) > 2 &&
			!strings.Contains(s[len(q[0]):len(s)-len(q[1])], q[0]) {
			s = strings.TrimSpace(s[len(q[0]) : len(s)-len(q[1])])
		}
	}
	return s
}

// MaxSide is the longest side an image is sent to the chat model at.
const MaxSide = 1024

// ImageDataURL decodes an image (PNG, JPEG, GIF, WebP), shrinks it to
// MaxSide and returns it as a JPEG data: URL.
func ImageDataURL(data []byte) (string, error) {
	src, err := pic.Decode(data)
	if err != nil {
		return "", err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return "", errors.New("empty image")
	}
	if s := max(w, h); s > MaxSide {
		w, h = max(1, w*MaxSide/s), max(1, h*MaxSide/s)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src) // transparency on white
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 90}); err != nil {
		return "", err
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}
