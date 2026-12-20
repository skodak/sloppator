package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/skodak/sloppator/go/internal/store"
	"github.com/skodak/sloppator/go/internal/webui"
)

// changePassword is --password: the new one, or it is asked for, and then an empty
// answer removes the old one.
func changePassword(st *store.Store, file, password string) error {
	if password == "" {
		var err error
		if password, err = askNewPassword("New web password (just Enter for none): ", true); err != nil {
			return fmt.Errorf("--password: %w", err)
		}
	}
	if password != "" {
		return savePassword(st, file, password)
	}
	if err := os.Remove(file); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "there is no web password")
		return nil
	} else if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "web password removed")
	return st.DeleteSessions(true)
}

// savePassword logs everyone out, unless it is the same password again.
func savePassword(st *store.Store, file, password string) error {
	if webui.IsPassword(file, password) {
		fmt.Fprintln(os.Stderr, "that is the web password already")
		return nil
	}
	if err := webui.SetPassword(file, password); err != nil {
		return err
	}
	if err := st.DeleteSessions(true); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "new web password saved in %s; all browsers logged out\n", file)
	return nil
}

// askNewPassword asks until the same password is typed twice. An empty one is an
// answer only when none may be chosen.
func askNewPassword(prompt string, none bool) (string, error) {
	for {
		first, err := askHidden(prompt)
		if err != nil {
			return "", err
		}
		if first == "" {
			if none {
				return "", nil
			}
			continue
		}
		second, err := askHidden("The same again: ")
		if err != nil {
			return "", err
		}
		if first == second {
			return first, nil
		}
		fmt.Fprintln(os.Stderr, "These two differ, try again.")
	}
}

var errNoTerminal = errors.New("there is no terminal to ask at, give the value after =, as in --password=NEW")

var stdin = bufio.NewReader(os.Stdin)

// stty is on every Linux and macOS and saves a module.
func stty(args ...string) (string, error) {
	c := exec.Command("stty", args...)
	c.Stdin = os.Stdin
	out, err := c.Output()
	return strings.TrimSpace(string(out)), err
}

// askLine and askHidden read a line from the terminal, the second without showing
// it; variables for the tests.
var askLine = func(prompt string) (string, error) {
	if _, err := stty("-g"); err != nil {
		return "", errNoTerminal
	}
	return readLine(prompt)
}

var askHidden = func(prompt string) (string, error) {
	was, err := stty("-g")
	if err != nil {
		return "", errNoTerminal
	}
	// Ctrl+C must not leave the terminal without echo.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	defer close(done)
	defer signal.Stop(sig)
	go func() {
		select {
		case <-sig:
			_, _ = stty(was)
			fmt.Fprintln(os.Stderr)
			os.Exit(130)
		case <-done:
		}
	}()
	if _, err := stty("-echo"); err != nil {
		return "", err
	}
	defer func() {
		_, _ = stty(was)
		fmt.Fprintln(os.Stderr)
	}()
	return readLine(prompt)
}

func readLine(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	line, err := stdin.ReadString('\n')
	if err != nil { // Ctrl+D is no answer
		return "", errors.New("no answer, nothing changed")
	}
	return strings.TrimRight(line, "\r\n"), nil
}
