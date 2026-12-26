package webui

// The radio: a window of its own that plays the songs of the stash, new ones first, and
// makes more of the one it plays.

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// station is what the radio can be tuned to: a folder with songs in it, or anywhere inside.
type station struct {
	ID   int64
	Name string
}

type radioView struct {
	Stations []station
	Models   []string // written on the dial, as cities once were
}

func (s *Server) handleRadio(w http.ResponseWriter, r *http.Request) {
	songs, err := s.st.Songs(0)
	if err != nil {
		serverError(w, err)
		return
	}
	d := radioView{Models: s.cfg().PresetsFor(config.Music)}
	folders := map[int64]bool{}
	for _, x := range songs {
		if folders[x.FolderID] {
			continue
		}
		folders[x.FolderID] = true
		name, err := s.st.FolderPath(x.FolderID)
		if err != nil {
			serverError(w, err)
			return
		}
		d.Stations = append(d.Stations, station{x.FolderID, name})
	}
	slices.SortFunc(d.Stations, func(a, b station) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "radio", v)
}

// radioSong is a song as the script of the radio gets it (radio.js).
type radioSong struct {
	ID       int64   `json:"id"`
	UUID     string  `json:"uuid"`
	Prompt   int64   `json:"prompt"`
	Revision int64   `json:"rev"`
	Name     string  `json:"name"`
	Model    string  `json:"model"`
	Seed     int64   `json:"seed,string"`    // too long for a number of a script
	Line     string  `json:"line,omitempty"` // the first one that is sung
	URL      string  `json:"url"`
	Seconds  float64 `json:"seconds"`
	Fresh    bool    `json:"fresh,omitempty"`
	Flagged  bool    `json:"flagged,omitempty"`
}

// handleRadioSongs answers with the songs of a station, and how many are still to be made.
func (s *Server) handleRadioSongs(w http.ResponseWriter, r *http.Request) {
	folder, _ := strconv.ParseInt(r.URL.Query().Get("folder"), 10, 64)
	songs, err := s.st.Songs(max(folder, 0))
	if err != nil {
		serverError(w, err)
		return
	}
	out := struct {
		Songs   []radioSong `json:"songs"`
		Waiting int         `json:"waiting"`
		Paused  bool        `json:"paused"`
		Failed  string      `json:"failed,omitempty"` // why the album asked for never comes
	}{Songs: []radioSong{}, Paused: s.cfg().Paused}
	for _, x := range songs {
		out.Songs = append(out.Songs, radioSong{x.ID, x.UUID, x.PromptID, x.Revision, x.Name, x.Preset, x.Seed, firstSung(x.Text), sel{Folder: x.FolderID, Prompt: x.PromptID, Image: x.ID}.URL(), x.Length.Seconds(), !x.Seen, x.Flagged})
	}
	if out.Waiting, err = s.songsWaiting(); err != nil {
		serverError(w, err)
		return
	}
	if album, _ := strconv.ParseInt(r.URL.Query().Get("album"), 10, 64); album > 0 && !slices.ContainsFunc(songs, func(x store.Song) bool { return x.PromptID == album }) {
		if out.Failed, err = s.albumFailed(album); err != nil {
			serverError(w, err)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// firstSung is the first line of the lyrics: the songs of an album, all of one prompt, are told apart by it.
func firstSung(text string) string {
	_, lyrics := gen.SplitSong(text)
	for l := range strings.SplitSeq(lyrics, "\n") {
		if l = strings.TrimSpace(l); l != "" && l[0] != '[' {
			return firstWords(l, 60)
		}
	}
	return ""
}

func (s *Server) songsWaiting() (n int, err error) {
	queued, err := s.st.QueuedJobs()
	if err != nil {
		return 0, err
	}
	running, err := s.st.RunningJobs()
	if err != nil {
		return 0, err
	}
	music := map[int64]bool{}
	for _, j := range append(queued, running...) {
		if j.Lane == store.LaneChat || !j.PromptID.Valid {
			continue
		}
		is, known := music[j.PromptID.Int64]
		if !known {
			p, err := s.st.Prompt(j.PromptID.Int64)
			is = err == nil && p.Music()
			music[j.PromptID.Int64] = is
		}
		if is {
			n++
		}
	}
	return n, nil
}

// handleRadioHeard: a song that was played to its end is no longer new.
func (s *Server) handleRadioHeard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := s.st.MarkImageSeen(id); err != nil {
		serverError(w, err)
		return
	}
	s.settle()
	w.WriteHeader(http.StatusNoContent)
}

// handleRadioMore is "Sell the song to another group!": this very song once more, by another model. It stands beside it in the history, however old its
// revision.
func (s *Server) handleRadioMore(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	if err == nil && img.Media != store.MediaMusic {
		err = store.ErrNotFound
	}
	if err != nil {
		fail(w, err)
		return
	}
	c := s.cfg()
	name := otherGroup(c, img)
	if name == "" {
		http.Error(w, "No model preset can sing this one.", http.StatusBadRequest)
		return
	}
	jobs := []store.NewJob{{PromptID: img.PromptID, Params: soldSong(c, name, img)}}
	// Behind what the user asks for in the page itself.
	if _, err := s.st.Enqueue(store.LaneBackground, jobs); err != nil {
		serverError(w, err)
		return
	}
	s.poke()
	s.hub.notify(event{Topic: evQueue})
	fmt.Fprintf(w, "Sold to %s.%s", name, s.pausedNote())
}

// otherGroup is a model preset for the song of img, by chance one with another model than that; "" = there is none at all. Never a MiniMax by
// itself, as its license is not for everywhere.
func otherGroup(c *config.Config, img store.Image) string {
	_, lyrics := gen.SplitSong(img.Prompt)
	var others, same []string
	for _, name := range c.PresetsFor(config.Music) {
		switch p := c.Presets[name]; {
		case p.Model == img.Model:
			same = append(same, name)
		case p.WorksLike() == config.MiniMaxMusic, gen.Limits(p).NeedsLyrics && strings.TrimSpace(lyrics) == "":
		default:
			others = append(others, name)
		}
	}
	switch {
	case len(others) > 0:
		return others[rand.IntN(len(others))]
	case slices.Contains(same, img.PresetName):
		return img.PresetName
	case len(same) > 0:
		return same[0]
	}
	return ""
}

// soldSong is the song of img for a model preset, from its text alone: as a cover the old singer would come along.
func soldSong(c *config.Config, name string, img store.Image) gen.Spec {
	seed, p := gen.RandomSeed(), c.Presets[name]
	_, lyrics := gen.SplitSong(img.Prompt)
	sp := gen.Spec{RevisionID: img.RevisionID, PresetName: name, Seed: &seed, Seconds: secondsLike(img, p, lyrics)}
	if l := mlx.SoundLanguage(img.Request); l != "" && l != p.Language && p.HasLanguage() {
		sp.Override = &gen.Override{Language: l}
	}
	return sp
}

// secondsLike is the length for p to make a song like img: as long as that was asked for, or as it became where it ended by itself; and never less
// than its lyrics need where the seconds are only the most.
func secondsLike(img store.Image, p config.Preset, lyrics string) int {
	secs, l := mlx.SoundSeconds(img.Request), gen.Limits(p)
	switch ended := gen.Limits(config.Preset{Media: config.Music, Model: img.Model}).Ends; {
	case ended && !l.Ends:
		secs = int((img.Length + 10*time.Second - 1) / (10 * time.Second) * 10)
	case !ended && l.Ends:
		secs = max(secs, gen.SongSeconds(p, lyrics))
	}
	return min(max(secs, l.Least), l.Most)
}
