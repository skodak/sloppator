package webui

import (
	"bytes"
	"cmp"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/store"
)

// "Stitch" of an archive makes one video of two (clip.Join), a new item: the two stay as they are, and the new
// one can be stitched again. Which frames to cut at is chosen in the browser (stitch.js), which can show them.

type stitchPart struct {
	store.ArchiveFile
	Frames, FPS int
	clip        *clip.Clip
}

type stitchPanel struct {
	Archive int64
	Parts   []stitchPart
}

// stitchID reads an id of a GET or a POST.
func stitchID(r *http.Request, field string) int64 {
	id, _ := strconv.ParseInt(r.FormValue(field), 10, 64)
	return id
}

// stitchParts reads the two videos asked for.
func (s *Server) stitchParts(r *http.Request, archiveID int64) (stitchPanel, error) {
	d := stitchPanel{Archive: archiveID}
	for _, field := range []string{"first", "second"} {
		f, err := s.st.ArchiveFile(stitchID(r, field))
		if err != nil {
			return d, err
		}
		if !f.Video() || f.ArchiveID != archiveID {
			return d, errors.New("choose two videos of this archive")
		}
		b, err := os.ReadFile(filepath.Join(s.st.Dir, filepath.FromSlash(f.File)))
		if err != nil {
			return d, err
		}
		c, err := clip.Read(b)
		if err != nil {
			return d, err
		}
		d.Parts = append(d.Parts, stitchPart{f, len(c.Frames), c.FPS, c})
	}
	a, b := d.Parts[0], d.Parts[1]
	if a.Width != b.Width || a.Height != b.Height {
		return d, errors.New("only videos of the same size can be stitched: these are " + a.Size() + " and " + b.Size())
	}
	return d, nil
}

func (s *Server) handleStitchPanel(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	d, err := s.stitchParts(r, id)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "stitch", v)
}

func (s *Server) handleStitch(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	d, err := s.stitchParts(r, id)
	if err != nil {
		fail(w, err)
		return
	}
	a, b, end, begin := d.Parts[0], d.Parts[1], int(formID(r, "end")), int(formID(r, "begin"))
	var out bytes.Buffer
	if err := clip.Join(&out, a.clip, b.clip, end, begin); err != nil {
		fail(w, err)
		return
	}
	frames := end + b.Frames - begin + 1
	f, err := s.st.AddStitched(a.ArchiveFile, out.Bytes(), time.Duration(frames)*time.Second/time.Duration(a.FPS), stitchName(a.Name, b.Name),
		[]store.StitchPart{{ID: a.ID, Name: a.Name, From: 1, To: end}, {ID: b.ID, Name: b.Name, From: begin, To: b.Frames}})
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{"mig:stitched": f.ID}))
	w.WriteHeader(http.StatusNoContent)
}

// stitchName joins the names, each part of them once, as far as a name can be long.
func stitchName(names ...string) string {
	var out []string
	for _, n := range names {
		for _, part := range strings.Split(cmp.Or(n, "(no name)"), " + ") {
			if len(out) == 0 || !slices.Contains(out, part) {
				out = append(out, part)
			}
		}
	}
	name := strings.Join(out, " + ")
	if r := []rune(name); len(r) > 200 {
		name = string(r[:199]) + "…"
	}
	return name
}
