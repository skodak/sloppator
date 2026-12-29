package webui

// Small helpers of the handlers: reading requests, answering with triggers and errors.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/skodak/sloppator/go/internal/store"
)

// Conventions. Actions answer in one of three ways:
//   - a fragment to swap (the column the user acted in);
//   - HX-Location / HX-Redirect when the selection changes (new, copy, delete);
//   - 204 plus HX-Trigger for what only the page script does (close a dialog,
//     put text in the editor).
// Every change then calls settle(), so the other columns and other tabs
// refresh through the event stream. Errors are plain-text 4xx: ui.js shows
// them in the toast.

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// pathPart is the part of a prompt that a request about its text, marks or results is for.
func pathPart(r *http.Request) (store.PartID, bool) {
	id, ok := pathID(r)
	return store.PartID(id), ok
}

func formID(r *http.Request, key string) int64 {
	id, _ := strconv.ParseInt(r.PostFormValue(key), 10, 64)
	return max(id, 0)
}

func formText(r *http.Request) string {
	return strings.ReplaceAll(r.PostFormValue("text"), "\r\n", "\n")
}

// fail answers an action error: not-found as 404, the rest as 400, with a
// message the toast shows.
func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, "It is not there any more (deleted in another tab?).", http.StatusNotFound)
	default:
		http.Error(w, capitalize(err.Error())+".", http.StatusBadRequest)
	}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// headerJSON is JSON for a header. Browsers read headers as Latin-1, so
// everything beyond ASCII is escaped: a "—" would arrive as three characters.
func headerJSON(v any) string {
	b, _ := json.Marshal(v)
	var out strings.Builder
	for _, r := range string(b) {
		switch {
		case r < 0x80:
			out.WriteRune(r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}

// trigger sets HX-Trigger with one event and its detail.
func trigger(w http.ResponseWriter, name string, detail any) {
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{name: detail}))
}

// navigate has the page load another selection (a full load: simplest, and
// the event stream reconnects with a replay).
func navigate(w http.ResponseWriter, to sel) {
	w.Header().Set("HX-Redirect", to.URL())
	w.WriteHeader(http.StatusNoContent)
}

// trigger2 adds an event without detail to HX-Trigger, keeping one already set.
func trigger2(w http.ResponseWriter, name string) { triggerAlso(w, name, nil) }

// triggerAlso is trigger2 with a detail.
func triggerAlso(w http.ResponseWriter, name string, detail any) {
	m := map[string]any{}
	if cur := w.Header().Get("HX-Trigger"); cur != "" {
		_ = json.Unmarshal([]byte(cur), &m)
	}
	m[name] = detail
	w.Header().Set("HX-Trigger", headerJSON(m))
}
