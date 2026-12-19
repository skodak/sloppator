package ai

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Ready is a ready-made request: the ⋮ menu beside the Ask field puts its
// text into the field, where it can be changed before it is sent.
type Ready struct {
	Name, Text string
}

//go:embed requests.md
var builtin string

// BuiltinRequests is the text of the requests that come with the program.
func BuiltinRequests() string { return builtin }

// ParseRequests reads requests written as Markdown: a "# Name" line, below
// it the text. A name without text is its own text. "## Name", the form used
// at first, still works; deeper headings belong to the text.
func ParseRequests(md string) ([]Ready, error) {
	var out []Ready
	var body []string
	end := func() {
		if len(out) == 0 {
			return
		}
		r := &out[len(out)-1]
		if r.Text = strings.TrimSpace(strings.Join(body, "\n")); r.Text == "" {
			r.Text = r.Name
		}
	}
	for i, line := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		if name, ok := requestName(line); ok {
			if name == "" {
				return nil, fmt.Errorf("line %d: the name is missing after #", i+1)
			}
			end()
			out, body = append(out, Ready{Name: name}), nil
			continue
		}
		if len(out) == 0 && strings.TrimSpace(line) != "" {
			return nil, fmt.Errorf("line %d: every request starts with a line like \"# Name\"", i+1)
		}
		body = append(body, line)
	}
	end()
	return out, nil
}

// requestName reads a line that starts a request. A single # needs a space
// after it, so that "#1" can begin a line of text.
func requestName(line string) (string, bool) {
	name, ok := strings.CutPrefix(line, "##")
	if ok {
		ok = !strings.HasPrefix(name, "#")
	} else if name, ok = strings.CutPrefix(line, "#"); ok {
		ok = strings.TrimSpace(name) == "" || name[0] == ' ' || name[0] == '\t'
	}
	return strings.TrimSpace(name), ok
}

func requestsFile(dir string) string { return filepath.Join(dir, "requests.md") }

// OwnRequests reads the user's own requests from the instructions folder;
// "" when there are none yet.
func OwnRequests(dir string) (string, error) {
	b, err := os.ReadFile(requestsFile(dir))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// SaveOwnRequests checks and writes them; a failed write leaves the old file.
func SaveOwnRequests(dir, md string) error {
	if _, err := ParseRequests(md); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := requestsFile(dir) + ".tmp"
	if err := os.WriteFile(tmp, []byte(md), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, requestsFile(dir))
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
