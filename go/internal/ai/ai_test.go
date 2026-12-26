package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skodak/sloppator/go/internal/mlx"
)

type fake struct {
	req    mlx.ChatRequest
	answer string
}

func (f *fake) Chat(_ context.Context, req mlx.ChatRequest, on func(string)) (string, error) {
	f.req = req
	if on != nil {
		on(f.answer)
	}
	return f.answer, nil
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"  A cat.  ":                     "A cat.",
		"```\nA cat.\n```":               "A cat.",
		"```text\nA cat on a roof.\n```": "A cat on a roof.",
		"Prompt: A cat.":                 "A cat.",
		`"A cat."`:                       "A cat.",
		"“A cat.”":                       "A cat.",
		`"A" cat and a "dog"`:            `"A" cat and a "dog"`,
		"A sign that reads \"OPEN\".":    "A sign that reads \"OPEN\".",
		"<<<\nA cat at night.\n>>>\n```": "A cat at night.",
		"A cat.\n```":                    "A cat.",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInstructions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "instructions")
	if got := Instructions(dir, Write); !strings.Contains(got, "Answer with the prompt text only") {
		t.Errorf("built-in write: %q", got)
	}
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "improve.md"), []byte("MY RULES"), 0o600)
	os.WriteFile(filepath.Join(dir, "describe.md"), []byte(" \n"), 0o600)
	if got := Instructions(dir, Improve); got != "MY RULES" {
		t.Errorf("own file not used: %q", got)
	}
	if got := Instructions(dir, Describe); !strings.Contains(got, "recreate it") {
		t.Errorf("an empty file falls back: %q", got)
	}
	var own []string
	for _, f := range InstructionFiles(dir) {
		if f.Own {
			own = append(own, f.Name)
		}
	}
	if len(own) != 1 || own[0] != "improve.md" {
		t.Errorf("own files %q", own)
	}
}

func TestRun(t *testing.T) {
	f := &fake{answer: "```\nA cat at night.\n```"}
	dir := t.TempDir()
	got, err := Run(context.Background(), f, mlx.ChatRequest{Model: "chat-model"}, dir, Spec{Task: Improve, Request: "at night", BaseText: "A cat."}, nil, nil)
	if err != nil || got != "A cat at night." {
		t.Fatalf("%q %v", got, err)
	}
	if f.req.Model != "chat-model" || f.req.EnableThinking || len(f.req.Messages) != 2 {
		t.Errorf("request %+v", f.req)
	}
	if u := f.req.Messages[1].Content.(string); !strings.Contains(u, "<<<\nA cat.\n>>>") || !strings.Contains(u, "Change: at night") {
		t.Errorf("user message %q", u)
	}
	if _, err := Run(context.Background(), f, mlx.ChatRequest{Model: "m"}, dir, Spec{Task: Improve, BaseText: "x"}, nil, nil); err == nil {
		t.Error("improve without a request")
	}
	if _, err := Run(context.Background(), f, mlx.ChatRequest{Model: "m"}, dir, Spec{Task: Write}, nil, nil); err == nil {
		t.Error("write without anything")
	}
	short, warm := f.req.MaxTokens, 0.4
	if _, err := Run(context.Background(), f, mlx.ChatRequest{Model: "m", Temperature: &warm, EnableThinking: true}, dir, Spec{Task: Write, Request: "a cat"}, nil, nil); err != nil ||
		f.req.Temperature != &warm || !f.req.EnableThinking || f.req.MaxTokens <= short {
		t.Errorf("%v, request %+v", err, f.req)
	}
	f.answer = "  "
	if _, err := Run(context.Background(), f, mlx.ChatRequest{Model: "m"}, dir, Spec{Task: Write, Request: "a cat"}, nil, nil); err == nil {
		t.Error("empty answer")
	}
	f.answer = "A red square."
	if _, err := Run(context.Background(), f, mlx.ChatRequest{Model: "m"}, dir, Spec{Task: Describe, ImageID: 3}, []string{"data:image/jpeg;base64,AA=="}, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(f.req.Messages[1])
	if !strings.Contains(string(raw), `"type":"image_url"`) {
		t.Errorf("describe message %s", raw)
	}
}

func TestImageDataURL(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3000, 1500))
	for x := 0; x < 3000; x++ {
		src.Set(x, 10, color.NRGBA{255, 0, 0, 255})
	}
	var b bytes.Buffer
	png.Encode(&b, src)
	u, err := ImageDataURL(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	data, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(u, "data:image/jpeg;base64,"))
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != 1024 || img.Bounds().Dy() != 512 {
		t.Fatalf("%v %v", img.Bounds(), err)
	}
	if _, err := ImageDataURL([]byte("not an image")); err == nil {
		t.Error("garbage accepted")
	}
}

func TestRunChat(t *testing.T) {
	f := &fake{answer: "\n```go\nx := 1\n```\n"}
	turns := []Turn{{"user", "Hi"}, {"assistant", "Hello."}, {"user", "Code?"}}
	text, err := RunChat(context.Background(), f, mlx.ChatRequest{Model: "m"}, t.TempDir(), Regulars()[0], "ABOUT.", turns, nil)
	if err != nil || text != "```go\nx := 1\n```" { // trimmed only, the fence stays
		t.Fatalf("%q %v", text, err)
	}
	ms := f.req.Messages
	if len(ms) != 4 || ms[0].Role != "system" || !strings.Contains(ms[0].Content.(string), "through Sloppator") || !strings.HasSuffix(ms[0].Content.(string), "knows every button.\"\n\nABOUT.") ||
		ms[2].Content != "Hello." || ms[3].Role != "user" || f.req.MaxTokens != 4096 {
		t.Errorf("%+v", f.req)
	}
	if _, err := RunChat(context.Background(), f, mlx.ChatRequest{}, t.TempDir(), Regulars()[0], "", turns[:2], nil); err == nil {
		t.Error("answered an answer")
	}
	f.answer = "  "
	if _, err := RunChat(context.Background(), f, mlx.ChatRequest{}, t.TempDir(), Regulars()[0], "", turns, nil); err == nil {
		t.Error("empty answer")
	}
}

func TestMates(t *testing.T) {
	dir := InstructionsDir(t.TempDir())
	names := func(ms []Mate) string {
		var out []string
		for _, m := range ms {
			if m.Line == "" || m.Text == "" || strings.HasPrefix(m.Text, "#") || strings.HasPrefix(m.Text, ">") {
				t.Errorf("%+v", m)
			}
			out = append(out, m.ID+"="+m.Name)
		}
		return strings.Join(out, ", ")
	}
	if got := names(Regulars()); got != "bloke=Good bloke, racer=Boy racer, bro=Bro, video=Video guy, composer=Composer guy, support=Support guy" {
		t.Error(got)
	}
	if got := Mates(dir); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	text := "BAH.\n\n  # no  name\n> no line"
	dave, err := SaveMate(dir, Mate{Name: " Dave / the\n plumber ", Line: "Says no", Text: "\r\n" + strings.ReplaceAll(text, "\n", "\r\n") + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	bro, err := SaveMate(dir, Mate{Name: "Bro", Text: "> A quote."})
	if err != nil {
		t.Fatal(err)
	}
	got := Mates(dir)
	if len(got) != 2 || got[0] != (Mate{ID: dave, Name: "Dave / the plumber", Line: "Says no", Text: text}) || got[1] != (Mate{ID: bro, Name: "Bro", Text: "> A quote."}) {
		t.Fatalf("%+v", got)
	}
	got[0].Name = "Support Dave" // the order stays
	if _, err := SaveMate(dir, got[0]); err != nil || Mates(dir)[0].Name != "Support Dave" || !Mates(dir)[0].Support() {
		t.Errorf("%v %+v", err, Mates(dir))
	}
	for _, no := range []Mate{{Text: "x"}, {Name: "x", Text: MateSkeleton}, {Name: strings.Repeat("é", 65), Text: "x"}, {ID: "bro", Name: "x", Text: "x"}, {ID: "../x", Name: "x", Text: "x"}} {
		if _, err := SaveMate(dir, no); err == nil {
			t.Errorf("saved %+v", no)
		}
	}
	os.WriteFile(filepath.Join(filepath.Dir(dir), "mates", "notes.md"), []byte("# Notes\n\nx"), 0o600)
	for id, want := range map[string]string{"": "bloke", "gone": "bloke", "../mates/notes": "bloke", "notes": "bloke", "Chat bloke": "bloke", "Video guy": "video", "bro": "bro", "Bro": "bro", bro: bro, dave: dave} {
		if m := MateOf(dir, id); m.ID != want {
			t.Errorf("%q is %+v", id, m)
		}
	}
	f := &fake{answer: "x"}
	for id, want := range map[string]string{dave: text, "bloke": "knows every button.\"", "support": "", "video": "frame and the archive.", "composer": "every button.\""} {
		m := MateOf(dir, id)
		if _, err := RunChat(context.Background(), f, mlx.ChatRequest{}, dir, m, "ABOUT.", []Turn{{"user", "Hi"}}, nil); err != nil {
			t.Fatal(err)
		}
		s := f.req.Messages[0].Content.(string)
		if !strings.HasSuffix(s, want+"\n\nABOUT.") || !strings.Contains(s, "nowhere else") || strings.Contains(s, m.Line) {
			t.Errorf("%q: %q", id, s)
		}
		if strings.Contains(s, "A picture says it better") == (m.Support() || m.Videos() || m.Songs()) {
			t.Errorf("%q: show.md is for all who do not give support or make videos or songs", id)
		}
		if strings.Contains(s, "the Video guy does") == m.Videos() {
			t.Errorf("%q: video.md is for all but the Video guy", id)
		}
		if strings.Contains(s, "Composer guy does") == m.Songs() {
			t.Errorf("%q: music.md is for all but the Composer guy", id)
		}
	}
	raw, err := SaveMate(dir, Mate{Name: "Support nobody", Text: " \n"})
	if err != nil {
		t.Fatal(err)
	}
	if m := MateOf(dir, raw); !m.Raw() || m.Name != "Support nobody" || Regulars()[0].Raw() {
		t.Errorf("%+v", m)
	}
	if _, err := RunChat(context.Background(), f, mlx.ChatRequest{}, dir, MateOf(dir, raw), "ABOUT.", []Turn{{"user", "Hi"}}, nil); err != nil || len(f.req.Messages) != 1 || f.req.Messages[0].Content != "Hi" {
		t.Errorf("not raw: %v %+v", err, f.req.Messages)
	}
	if _, err := DeleteMate(dir, raw); err != nil {
		t.Error(err)
	}
	if m, err := DeleteMate(dir, dave); err != nil || m.Text != text {
		t.Errorf("%v %+v", err, m)
	}
	if _, err := DeleteMate(dir, "bro"); err == nil {
		t.Error("a regular was deleted")
	}
	if len(Mates(dir)) != 1 || MateOf(dir, dave).ID != Bloke {
		t.Error("still there")
	}
}

func TestAbout(t *testing.T) {
	for _, c := range []struct{ server, place, want string }{
		{"mlx-serve", mlx.ThisComputer, "You are the model m, served by mlx-serve, on the user's own computer. Nothing said here leaves it."},
		{"organization-owner", mlx.LocalNetwork, "You are the model m, on another computer in the user's local network. Nothing said here leaves that network."},
		{"", mlx.Internet, "You are the model m, on a server on the internet: all that is said here goes there."},
	} {
		if got := About("m", c.server, c.place); got != c.want {
			t.Errorf("About(%q, %q) = %q", c.server, c.place, got)
		}
	}
}
