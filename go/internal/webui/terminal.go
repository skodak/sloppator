package webui

import (
	"io"
	"os"
	"sync"
)

// terminal is where sloppator runs: what it has to say, and while the demo is made a dot for each new drip, so that it looks alive.
type terminal struct {
	mu   sync.Mutex
	w    io.Writer
	tty  bool // it is one, not a file
	dots bool // between begin and end
	open bool // the last line ends with a dot
}

var term = newTerminal(os.Stderr)

func newTerminal(f *os.File) *terminal {
	fi, err := f.Stat()
	return &terminal{w: f, tty: err == nil && fi.Mode()&os.ModeCharDevice != 0}
}

// Write begins a new line after dots.
func (t *terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open {
		t.open = false
		if _, err := t.w.Write([]byte("\n")); err != nil {
			return 0, err
		}
	}
	return t.w.Write(p)
}

// begin starts the line for the dots.
func (t *terminal) begin(text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tty && !t.open {
		_, err := io.WriteString(t.w, text)
		t.open, t.dots = err == nil, true
	}
}

// end puts the last word after the dots.
func (t *terminal) end(text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open {
		text = " " + text
	}
	_, _ = io.WriteString(t.w, text+"\n")
	t.open, t.dots = false, false
}

func (t *terminal) dot() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dots {
		_, err := t.w.Write([]byte("."))
		t.open = err == nil
	}
}
