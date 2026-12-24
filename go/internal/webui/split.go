package webui

import (
	"bytes"
	"cmp"
	"errors"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/store"
)

// "Split video" of an archive cuts one video into pieces and leaves some out (clip.Cut): one new item of those that stay,
// or one of each. Where to cut is chosen in the browser (split.js).

type splitPanel struct {
	store.ArchiveFile
	Frames, FPS int
}

// NewName is a suggestion, short enough for a number.
func (d splitPanel) NewName() string {
	name := []rune(cmp.Or(d.Name, "video"))
	return string(name[:min(len(name), 190)]) + " cut"
}

// maxPieces is the most of them.
const maxPieces = 50

func (s *Server) splitClip(r *http.Request) (f store.ArchiveFile, c *clip.Clip, err error) {
	id, _ := pathID(r)
	if f, err = s.st.ArchiveFile(id); err != nil {
		return f, nil, err
	}
	if !f.Video() {
		return f, nil, errors.New("only a video can be split")
	}
	b, err := os.ReadFile(filepath.Join(s.st.Dir, filepath.FromSlash(f.File)))
	if err != nil {
		return f, nil, err
	}
	c, err = clip.Read(b)
	return f, c, err
}

func (s *Server) handleSplitPanel(w http.ResponseWriter, r *http.Request) {
	f, c, err := s.splitClip(r)
	if err != nil {
		fail(w, err)
		return
	}
	v := s.baseView(r)
	v.Dialog = splitPanel{f, len(c.Frames), c.FPS}
	s.render(w, http.StatusOK, "split", v)
}

// parsePieces reads "1-20,45-97": in order, none over another.
func parsePieces(text string) ([]clip.Piece, error) {
	var out []clip.Piece
	last := 0
	for _, part := range strings.Split(text, ",") {
		a, b, _ := strings.Cut(part, "-")
		from, err1 := strconv.Atoi(a)
		to, err2 := strconv.Atoi(b)
		if err1 != nil || err2 != nil || from <= last || to < from || len(out) >= maxPieces {
			return nil, errors.New("these pieces cannot be cut")
		}
		out, last = append(out, clip.Piece{From: from, To: to}), to
	}
	return out, nil
}

// handleSplit makes one video of the pieces, or with "each" one of each, which get numbers after the name. The browser
// sends the first picture of every new video ("still"), as nothing here can read them.
func (s *Server) handleSplit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxDrawn)
	if err := r.ParseMultipartForm(maxDrawn); err != nil {
		fail(w, errors.New("the request is broken"))
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, c, err := s.splitClip(r)
	if err != nil {
		fail(w, err)
		return
	}
	pieces, err := parsePieces(r.PostFormValue("pieces"))
	if err != nil {
		fail(w, err)
		return
	}
	films := [][]clip.Piece{pieces}
	if r.PostFormValue("each") != "" {
		films = nil
		for _, p := range pieces {
			films = append(films, []clip.Piece{p})
		}
	}
	stills := r.MultipartForm.File["still"]
	name := cmp.Or(strings.TrimSpace(r.PostFormValue("name")), splitPanel{ArchiveFile: f}.NewName())
	if len([]rune(name)) > 195 { // room for the number
		fail(w, errors.New("a name has 195 characters at most here"))
		return
	}
	if len(stills) != len(films) {
		fail(w, errors.New("a picture sent along is broken"))
		return
	}
	// All of them first, then they are stored: half of it would be a mess.
	type made struct{ mp4, still []byte }
	var out []made
	for i, ps := range films {
		var m, still bytes.Buffer
		if err = clip.Cut(&m, c, ps); err == nil {
			img, e := drawnPicture(stills[i], c.W, c.H)
			if err = e; err == nil {
				err = png.Encode(&still, img)
			}
		}
		if err != nil {
			fail(w, err)
			return
		}
		out = append(out, made{m.Bytes(), still.Bytes()})
	}
	var first int64
	for i, ps := range films {
		n, title := 0, name
		var parts []store.StitchPart
		for _, p := range ps {
			n += p.To - p.From + 1
			parts = append(parts, store.StitchPartOf(f, p.From, p.To))
		}
		if len(films) > 1 {
			title += " " + strconv.Itoa(i+1)
		}
		item, err := s.st.AddCut(f.ArchiveID, out[i].mp4, out[i].still, time.Duration(n)*time.Second/time.Duration(c.FPS), title, parts)
		if err != nil {
			s.settle()
			fail(w, err)
			return
		}
		first = cmp.Or(first, item.ID)
	}
	s.settle()
	w.Header().Set("HX-Trigger", headerJSON(map[string]any{"mig:stitched": first}))
	w.WriteHeader(http.StatusNoContent)
}
