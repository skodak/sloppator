package ai

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Ready is a ready-made request of the ⋮ menu beside the Ask field. One for prompts
// goes into that field, one for edits is an instruction already and goes into the
// editor.
type Ready struct {
	Name, Text string
}

// Requests are the ready-made requests by what they are for.
type Requests struct {
	Prompts, Edits []Ready
}

//go:embed requests.md
var builtin string

// BuiltinRequests is the text of the requests that come with the program.
func BuiltinRequests() string { return builtin }

// The headings of the two types.
const (
	forPrompts = "Prompts"
	forEdits   = "Edits"
)

// requestType reads the line that begins a type.
func requestType(line string) string {
	if name, deep, ok := heading(line); ok && !deep {
		for _, t := range []string{forPrompts, forEdits} {
			if strings.EqualFold(name, t) {
				return t
			}
		}
	}
	return ""
}

// ParseRequests reads requests written as Markdown: "# Prompts" or "# Edits", below
// it "## Name" lines, each with its text below. A name without text is its own
// text. Deeper headings belong to the text. The form used before there were
// types, only "# Name" or "## Name", is all for prompts.
func ParseRequests(md string) (Requests, error) {
	var out Requests
	var body []string
	var to *[]Ready // of the current type
	open := false   // a request has begun
	end := func() {
		if !open {
			return
		}
		r := &(*to)[len(*to)-1]
		if r.Text = strings.TrimSpace(strings.Join(body, "\n")); r.Text == "" {
			r.Text = r.Name
		}
		open = false
	}
	for i, line := range strings.Split(TypedRequests(md), "\n") {
		if t := requestType(line); t != "" {
			end()
			if to = &out.Prompts; t == forEdits {
				to = &out.Edits
			}
			continue
		}
		name, deep, ok := heading(line)
		switch {
		case ok && name == "":
			return Requests{}, fmt.Errorf("line %d: the name is missing after #", i+1)
		case ok && !deep:
			return Requests{}, fmt.Errorf("line %d: # is only for \"# Prompts\" and \"# Edits\", a name needs two: \"## %s\"", i+1, name)
		case ok && to == nil:
			return Requests{}, fmt.Errorf("line %d: \"# Prompts\" or \"# Edits\" must come first", i+1)
		case ok:
			end()
			*to, body, open = append(*to, Ready{Name: name}), nil, true
		case !open && strings.TrimSpace(line) != "":
			return Requests{}, fmt.Errorf("line %d: every request starts with a line like \"## Name\"", i+1)
		default:
			body = append(body, line)
		}
	}
	end()
	return out, nil
}

// TypedRequests gives requests without types the heading "# Prompts"; only the lines
// with names change. Others, and what cannot be read, stay as they are.
func TypedRequests(md string) string {
	md = strings.ReplaceAll(md, "\r\n", "\n")
	lines := strings.Split(md, "\n")
	named := false
	for i, line := range lines {
		if requestType(line) != "" {
			return md
		}
		name, _, ok := heading(line)
		if !ok && !named && strings.TrimSpace(line) != "" || ok && name == "" {
			return md
		}
		if ok {
			named = true
			lines[i] = "## " + name
		}
	}
	if !named {
		return md
	}
	return "# " + forPrompts + "\n\n" + strings.Join(lines, "\n")
}

// heading reads a line with # or ##. A single # needs a space after it, so that "#1"
// can begin a line of text.
func heading(line string) (name string, deep, ok bool) {
	if name, deep = strings.CutPrefix(line, "##"); deep {
		ok = !strings.HasPrefix(name, "#")
	} else if name, ok = strings.CutPrefix(line, "#"); ok {
		ok = strings.TrimSpace(name) == "" || name[0] == ' ' || name[0] == '\t'
	}
	return strings.TrimSpace(name), deep, ok
}

func requestsFile(dir string) string { return filepath.Join(dir, "requests.md") }

// OwnRequests reads the user's own requests from the instructions folder;
// "" when there are none yet. Older files come with the types added.
func OwnRequests(dir string) (string, error) {
	b, err := os.ReadFile(requestsFile(dir))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return TypedRequests(string(b)), err
}

// SaveOwnRequests checks and writes them; a failed write leaves the old file.
func SaveOwnRequests(dir, md string) error {
	if _, err := ParseRequests(md); err != nil {
		return err
	}
	md = TypedRequests(md)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := requestsFile(dir) + ".tmp"
	if err := os.WriteFile(tmp, []byte(md), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, requestsFile(dir))
}

// AddOwnRequest puts a request at the end of those of its type in md, the text of the
// user's own ones.
func AddOwnRequest(md string, edit bool, text string) (string, error) {
	was, err := ParseRequests(md)
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(text)
	typ, pick := forPrompts, func(r Requests) []Ready { return r.Prompts }
	if edit {
		typ, pick = forEdits, func(r Requests) []Ready { return r.Edits }
	}
	for _, r := range pick(was) {
		if r.Text == text {
			return "", errors.New("it is among your requests already: " + r.Name)
		}
	}
	name := []rune(strings.TrimSpace(strings.TrimLeft(Title(text), "# \t")))
	if len(name) > 60 {
		name = append([]rune(strings.TrimSpace(string(name[:60]))), '…')
	}
	entry := "## " + string(name) + "\n" + text + "\n"
	lines := strings.Split(TypedRequests(md), "\n")
	end, in := -1, false // where the last part of this type ends
	for i, line := range lines {
		if t := requestType(line); t != "" {
			if in {
				end = i
			}
			in = t == typ
		}
	}
	if in {
		end = len(lines)
	}
	var out string
	if end < 0 {
		out = strings.TrimSpace(strings.Join(lines, "\n")) + "\n\n# " + typ + "\n\n" + entry
	} else {
		out = strings.TrimSpace(strings.Join(lines[:end], "\n")) + "\n\n" + entry
		if rest := strings.TrimSpace(strings.Join(lines[end:], "\n")); rest != "" {
			out += "\n" + rest + "\n"
		}
	}
	out = strings.TrimLeft(out, "\n")
	// Lines of the text that begin with # would become requests of their own.
	now, err := ParseRequests(out)
	if n := len(pick(was)); err != nil || len(pick(now)) != n+1 || pick(now)[n].Text != text {
		return "", errors.New("a line of it begins with #, which starts another request here: add it by hand")
	}
	return out, nil
}

// Title is a request in one line, for notes and headings: its first line.
func Title(request string) string {
	first, rest, _ := strings.Cut(strings.TrimSpace(request), "\n")
	first = strings.TrimSpace(first)
	if strings.TrimSpace(rest) != "" {
		first = strings.TrimSuffix(first, ".")
	}
	return first
}
