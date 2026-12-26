package webui

import (
	"fmt"
	"strings"
	"testing"
)

func TestTerminal(t *testing.T) {
	var out strings.Builder
	term := &terminal{w: &out, dots: true}
	fmt.Fprintln(term, "begin")
	term.dot()
	term.dot()
	fmt.Fprintln(term, "a fault")
	term.dot()
	fmt.Fprintln(term, "end")
	term.begin("Go: ")
	term.dot()
	term.end("Enjoy!")
	term.dots = false
	term.begin("Go: ")
	term.dot()
	if want := "begin\n..\na fault\n.\nend\nGo: . Enjoy!\n"; out.String() != want {
		t.Errorf("%q", out.String())
	}
}
