package webui

import (
	"fmt"
	"strings"
	"testing"
)

func TestTerminal(t *testing.T) {
	var out strings.Builder
	term := &terminal{w: &out, tty: true}
	fmt.Fprintln(term, "hello")
	term.dot() // not before
	term.begin("Go: ")
	term.dot()
	term.dot()
	fmt.Fprintln(term, "a fault")
	term.dot()
	term.end("Enjoy!")
	term.dot() // nor after
	term.tty = false
	term.begin("Go: ")
	term.dot()
	if want := "hello\nGo: ..\na fault\n. Enjoy!\n"; out.String() != want {
		t.Errorf("%q", out.String())
	}
}
