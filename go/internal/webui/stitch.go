package webui

import (
	"bytes"
	"cmp"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"io"
	"mime/multipart"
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
	Name    string // of the new one, a suggestion
	Own     bool   // no, typed by the user, before Swap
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

// Kinds of transitions to choose from.
func (stitchPanel) Kinds() []struct{ Value, Name string } {
	return []struct{ Value, Name string }{{"", "None"}, {"fade", "Fade over"}, {"black", "Black"}, {"white", "White"}, {"wipe", "Wipe"}, {"slime", "Slime"}}
}

func (s *Server) handleStitchPanel(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	d, err := s.stitchParts(r, id)
	if err != nil {
		fail(w, err)
		return
	}
	d.Name = strings.TrimSpace(r.FormValue("name"))
	if d.Own = d.Name != ""; !d.Own {
		d.Name = stitchName(d.Parts[0].Name, d.Parts[1].Name)
	}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "stitch", v)
}

// transitions are the kinds there are, and whether both videos are seen at the same time. What they look like is only in
// stitch.js, which draws them.
var transitions = map[string]bool{"fade": true, "wipe": true, "slime": true, "black": false, "white": false}

// maxTransition is the most frames of one, and maxDrawn of all bytes they come in, as PNG files.
const (
	maxTransition = 48
	maxDrawn      = 512 << 20
)

// drawnPicture reads one that the browser took from a video, which has its size.
func drawnPicture(hdr *multipart.FileHeader, w, h int) (image.Image, error) {
	f, err := hdr.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c, err := png.DecodeConfig(f)
	if err != nil || c.Width != w || c.Height != h {
		return nil, errors.New("a picture sent along is broken")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return png.Decode(f)
}

// drawnFrames reads the pictures of a transition ("frame", in their order), as big as the videos.
func drawnFrames(r *http.Request, w, h int) (t clip.Transition, kind string, err error) {
	if r.MultipartForm == nil || len(r.MultipartForm.File["frame"]) == 0 {
		return t, "", nil
	}
	files := r.MultipartForm.File["frame"]
	kind = r.FormValue("transition")
	over, ok := transitions[kind]
	if !ok || len(files) > maxTransition {
		return t, "", errors.New("there is no such transition")
	}
	t.Over = over
	for _, hdr := range files {
		img, err := drawnPicture(hdr, w, h)
		if err != nil {
			return t, "", err
		}
		rgba := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
		rgb := make([]byte, w*h*3)
		for i := range w * h {
			copy(rgb[i*3:i*3+3], rgba.Pix[i*4:])
		}
		t.Pictures = append(t.Pictures, rgb)
	}
	return t, kind, nil
}

func (s *Server) handleStitch(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") { // with a transition; all in memory, nothing in a temporary file
		r.Body = http.MaxBytesReader(w, r.Body, maxDrawn)
		if err := r.ParseMultipartForm(maxDrawn); err != nil {
			fail(w, errors.New("the transition is too big: try a shorter one"))
			return
		}
		defer r.MultipartForm.RemoveAll()
	}
	d, err := s.stitchParts(r, id)
	if err != nil {
		fail(w, err)
		return
	}
	a, b, end, begin := d.Parts[0], d.Parts[1], int(formID(r, "end")), int(formID(r, "begin"))
	name := cmp.Or(strings.TrimSpace(r.FormValue("name")), stitchName(a.Name, b.Name))
	if len([]rune(name)) > 200 {
		fail(w, errors.New("a name has 200 characters at most"))
		return
	}
	t, kind, err := drawnFrames(r, a.clip.W, a.clip.H)
	if err != nil {
		fail(w, err)
		return
	}
	var out bytes.Buffer
	if err := clip.Join(&out, a.clip, b.clip, end, begin, t); err != nil {
		fail(w, err)
		return
	}
	frames := end + b.Frames - begin + 1
	if t.Over {
		frames -= len(t.Pictures)
	}
	f, err := s.st.AddStitched(a.ArchiveFile, out.Bytes(), time.Duration(frames)*time.Second/time.Duration(a.FPS), name,
		[]store.StitchPart{store.StitchPartOf(a.ArchiveFile, 1, end), store.StitchPartOf(b.ArchiveFile, begin, b.Frames)}, kind, len(t.Pictures))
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
