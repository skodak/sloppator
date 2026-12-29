package webui

// The selection of a revision: which of the source media it uses, and how (store.Selection). On its page, in "Unsaved changes", and
// Restore revision.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

// selTile is a source as a revision uses it, or how that changed.
type selTile struct {
	Thumb string // "" = nothing to show
	Sound bool
	Video bool // all of it, or its sound
	Name  string
	What  string // what it is used as, or what changed
	Gone  string // why it is not what it was: "gone" or "replaced"
	Back  bool   // a copy can be made again
}

// selTiles shows a selection as it is found in all of the prompt. names: as the text calls them.
func (s *Server) selTiles(l store.Selection, all store.Sources, names map[int64]string) (out []selTile, err error) {
	for i, e := range l {
		t, err := s.selTile(e, all)
		if err != nil {
			return nil, err
		}
		t.What = usedAs(e)
		if n := names[int64(-i-1)]; n != "" {
			t.What = n
			if e.Frame > 0 {
				t.What += fmt.Sprintf(", frame %d", e.Frame)
			}
		}
		out = append(out, t)
	}
	return out, nil
}

func (s *Server) selTile(e store.Selected, all store.Sources) (t selTile, err error) {
	t = selTile{Gone: "gone", Sound: e.As == store.AsSound, Video: e.As == store.AsVideo}
	if i := slices.IndexFunc(all, func(x store.Source) bool { return x.Slot == e.Slot }); i >= 0 {
		if x := all[i]; e.Is(x) {
			if e.Frame > 0 {
				x.Use.Frame = e.Frame
			}
			t.Thumb, t.Name, t.Gone = x.ThumbURL(), x.Title(), ""
			if x.Empty() && t.Name == "" {
				t.Name = "Empty place"
			}
			return t, nil
		}
		t.Gone = "replaced"
	}
	o, err := s.st.OriginalOf(e)
	if errors.Is(err, store.ErrNotFound) {
		return t, nil
	}
	t.Thumb, t.Back = o.Thumb, true
	return t, err
}

func usedAs(e store.Selected) string {
	switch {
	case e.Frame > 0:
		return fmt.Sprintf("Frame %d", e.Frame)
	case e.As == store.AsVideo:
		return "Video"
	case e.As == store.AsSound:
		return "Sound"
	}
	return "Picture"
}

// callNames are the names of a selection in the text as they were then, by -1, -2 and so on.
func (v view) callNames(l store.Selection) map[int64]string {
	if v.Prompt.Listens() {
		return nil
	}
	var all store.Sources
	for i, e := range l {
		all = append(all, store.Source{ID: int64(-i - 1), UUID: "-", Media: e.Media, Use: store.Use{As: e.As, Frame: e.Frame}})
	}
	return gen.CallNames(v.Preset, v.Prompt.Media, all)
}

// selChanges are the differences between two selections, from old to new.
func (s *Server) selChanges(old, new store.Selection, all store.Sources) (out []selTile, err error) {
	add := func(e store.Selected, what string) {
		var t selTile
		if err == nil {
			t, err = s.selTile(e, all)
			t.What = what
			out = append(out, t)
		}
	}
	in := func(l store.Selection, slot int64) int {
		return slices.IndexFunc(l, func(e store.Selected) bool { return e.Slot == slot })
	}
	for _, e := range old {
		i := in(new, e.Slot)
		if i < 0 {
			add(e, "no longer used")
			continue
		}
		switch n := new[i]; {
		case n.UUID != e.UUID:
			add(n, "another one in its place")
		case n.As != e.As:
			add(n, usedAs(e)+" → "+usedAs(n))
		case n.Frame != e.Frame:
			add(n, fmt.Sprintf("frame %d → %d", e.Frame, n.Frame))
		}
	}
	for _, e := range new {
		if in(old, e.Slot) < 0 {
			add(e, "now used")
		}
	}
	return out, err
}

// here leaves out what is no change of the marks: places that are gone.
func here(l store.Selection, all store.Sources) store.Selection {
	return slices.DeleteFunc(slices.Clone(l), func(e store.Selected) bool {
		return !slices.ContainsFunc(all, func(x store.Source) bool { return x.Slot == e.Slot })
	})
}

// revisionSources fills what the page of a revision says of its selection.
func (s *Server) revisionSources(v *view) (err error) {
	d := v.Diff
	if d == nil || !d.Known {
		return nil
	}
	if d.Sources, err = s.selTiles(d.Uses, v.Sources, v.callNames(d.Uses)); err != nil {
		return err
	}
	for _, t := range d.Sources {
		d.TwoWays = d.TwoWays || t.Back
	}
	if d.View != viewChanges || !d.To.Known {
		return nil
	}
	a, b := d.Uses, d.To.Uses
	if d.Number > d.To.Number {
		a, b = b, a
	}
	d.Changed, err = s.selChanges(a, b, v.Sources)
	return err
}

// sourcesOf are the source media as an older revision uses them, for more results of it. The error is for the user.
func sourcesOf(v store.Revision, all store.Sources) (store.Sources, error) {
	if !v.Known {
		return all, nil
	}
	all, missing := v.Uses.In(all)
	if len(missing) > 0 {
		return nil, fmt.Errorf("rev%d was made from source media that are not there any more: open it and choose Restore revision", v.Number)
	}
	return all, nil
}

// handleRevisionRestore makes text and marks of a revision the unsaved ones and shows them; the notice has Undo.
func (s *Server) handleRevisionRestore(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	rev, err := s.st.Revision(id)
	if err != nil {
		fail(w, err)
		return
	}
	b, lost, err := s.st.Restore(rev, r.PostFormValue("files") == "1")
	if err != nil {
		fail(w, err)
		return
	}
	say := fmt.Sprintf("rev%d is in the editor again.", rev.Number)
	switch {
	case !rev.Known:
		say = fmt.Sprintf("The text of rev%d is in the editor again. What it used is not known: the marks stay.", rev.Number)
	case lost == 1:
		say += " One of its sources is gone."
	case lost > 1:
		say += fmt.Sprintf(" %d of its sources are gone.", lost)
	}
	s.settle()
	s.offerBack(w, b, say)
	to := parseSel(r.URL.Query()).WithDiff(0)
	w.Header().Set("HX-Push-Url", to.URL())
	// The editor takes text only when it is seen again.
	w.Header().Set("HX-Trigger-After-Swap", headerJSON(map[string]any{"mig:settext": map[string]any{"text": rev.Text, "prompt": rev.PromptID}}))
	r.URL.RawQuery = string(to.Query())
	s.section("diff")(w, r)
}

// offerBack keeps the draft that was replaced for the notice, which editor.js shows.
func (s *Server) offerBack(w http.ResponseWriter, b *store.Before, say string) {
	triggerAlso(w, "mig:draftgone", map[string]string{"say": say, "undo": s.draftUndo.add([]*store.Before{b})})
}

// handleDraftUndo puts it back and answers with its text for the editor.
func (s *Server) handleDraftUndo(w http.ResponseWriter, r *http.Request) {
	ds := s.draftUndo.take(r.PathValue("token"))
	if ds == nil {
		http.Error(w, "Too late to undo.", http.StatusGone)
		return
	}
	if err := s.st.UndoDraft(ds[0]); err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": ds[0].Text, "prompt": strconv.FormatInt(ds[0].PromptID, 10)})
}
