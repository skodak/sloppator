package webui

// "Listen to their new album!" on the radio: a new prompt beside the one of the song that plays, with a revision for each new
// song. The chat model writes them, one after another, and each is sung as a cover of the old song, so that it is the same band.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/skodak/sloppator/go/internal/ai"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/setup"
	"github.com/skodak/sloppator/go/internal/store"
)

// albumCovers says for each song of an album how closely it follows the old one. ACE-Step makes a song in 8 steps, and that is the part of
// them that hears the old song: these are 7, 6 and 5. With 4 (0.6 and 0.5 are the same) another person begins to sing; the more,
// the more the tunes are alike.
var albumCovers = []float64{0.9, 0.7, 0.8, 0.7, 0.9, 0.7, 0.8, 0.7}

// albumSubjects are what the songs are about, picked at random: left alone, a chat model writes about mirrors, shadows and broken glass each time.
var albumSubjects = []string{
	"a bus that never comes", "a neighbour who borrows everything", "the last biscuit in the tin", "a dog that runs away with a wig", "a holiday where it only rains",
	"an old car that starts only on Sundays", "a grandmother who races motorbikes", "a lost sock", "a job interview that goes wrong", "a goat at a wedding",
	"moving to the seaside", "a haircut nobody dares to mention", "the first day of spring in a big town", "a letter found in a second-hand coat", "a fridge that hums all night",
	"learning to swim at fifty", "a seagull that steals lunch", "two people who take the same train for years", "a power cut in a block of flats", "a burnt birthday cake",
	"a possum living in the roof", "a football team that always loses", "a shop that sells only umbrellas", "driving all night to say sorry", "a cat with three homes",
	"a bridge that is closed again", "winning a very small prize", "a kite caught in a tree", "a night nurse going home at dawn", "a map that is wrong",
	"the best soup in the world", "a parrot that knows too much",
}

// albumMoods and albumFronts are how the songs sound, also picked at random: left alone, they all have the mood and the instruments of the old one.
var (
	albumMoods = []string{"slow and sad", "fast and wild", "cheeky, at an easy walking speed", "slow and dreamy", "angry and fast", "happy, to dance to", "warm and calm", "proud, like a march",
		"nervous and quick", "tender, nearly whispered"}
	albumFronts = []string{"a piano", "an acoustic guitar", "a distorted electric guitar", "a brass section", "strings", "an accordion", "a funky bass", "an old organ", "hand claps and big drums",
		"a saxophone", "bright synthesizers", "a banjo"}
)

// albumPreset is the first model preset with the model for albums, "" = there is none. It is only that one: others were never tried, and older copies
// of ACE-Step lack a file for covers, which only shows when they are asked for one.
func (s *Server) albumPreset() string {
	c := s.cfg()
	for _, name := range c.PresetsFor(config.Music) {
		if c.Presets[name].Model == setup.MusicModel {
			return name
		}
	}
	return ""
}

// noAlbums says how to get it.
func (s *Server) noAlbums() string {
	if info, _, _ := s.lastInfo(); info.Has(setup.MusicModel) {
		return "Albums need the model " + setup.MusicModel + ". You have it: press + Use beside it in Settings."
	}
	return "Albums need the model " + setup.MusicModel + ". Download it in mlx-serve (6 GB), then press + Use beside it in Settings."
}

func (s *Server) handleRadioAlbum(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.st.Image(id)
	if err == nil && !img.Music() {
		err = store.ErrNotFound
	}
	if err != nil {
		fail(w, err)
		return
	}
	if why := s.albumLacks(img); why != "" {
		http.Error(w, why, http.StatusBadRequest)
		return
	}
	id, err = s.makeAlbum(img)
	if err != nil {
		fail(w, err)
		return
	}
	s.settle()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Prompt int64  `json:"prompt"`
		Say    string `json:"say"`
	}{id, "The band is in the studio…" + s.pausedNote()})
}

// Album makes one of a song for the demo, where all it takes is there.
func (s *Server) Album(img store.Image) error {
	if s.albumLacks(img) != "" {
		return nil
	}
	_, err := s.makeAlbum(img)
	return err
}

// albumLacks says why there can be no album of a song, "" = there can.
func (s *Server) albumLacks(img store.Image) string {
	switch {
	case s.albumPreset() == "":
		return s.noAlbums()
	case s.cfg().Chat.Model == "":
		return "Nobody can write the songs: choose a chat model in Settings."
	case gen.CoverSeconds(img.Length) == 0:
		return "This one is too short: it takes at least 10 seconds."
	}
	return ""
}

// makeAlbum makes the prompt of an album and queues the questions for its songs.
func (s *Server) makeAlbum(img store.Image) (promptID int64, err error) {
	preset := s.albumPreset()
	label, err := s.songName(img)
	if err != nil {
		return 0, err
	}
	p, x, err := s.st.NewAlbum(img, "Album: "+label, preset)
	if err != nil {
		return 0, err
	}
	style, lyrics := gen.SplitSong(img.Prompt)
	_, language := songLanguage(s.cfg().Presets[preset], img, lyrics)
	about, moods, fronts := rand.Perm(len(albumSubjects)), rand.Perm(len(albumMoods)), rand.Perm(len(albumFronts))
	var jobs []store.NewJob
	for i := range albumCovers {
		jobs = append(jobs, store.NewJob{PromptID: p.ID, Params: ai.Spec{Task: ai.Album, Song: true, Request: albumSubjects[about[i]], Turn: albumMoods[moods[i]] + ", with " + albumFronts[fronts[i]] + " in front", Style: style, BaseText: lyrics, Language: language,
			SourceID: x.ID, Track: i + 1, Tracks: len(albumCovers)}})
	}
	if _, err := s.st.Enqueue(store.LaneChat, jobs); err != nil {
		return 0, err
	}
	s.poke()
	s.hub.notify(event{Topic: evQueue})
	return p.ID, nil
}

// songName is what the radio calls a song; of an album it is that of the first one.
func (s *Server) songName(img store.Image) (string, error) {
	p, err := s.st.Prompt(img.PromptID)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(strings.TrimPrefix(p.Title, "Album: "))
	if name == "" {
		first, _, _ := strings.Cut(strings.TrimSpace(img.Prompt), "\n")
		name = firstWords(first, 40)
	}
	return name, nil
}

// albumSongs are the first lines of the songs an album has, for the next one to be about something else.
func (s *Server) albumSongs(promptID int64) (out []string) {
	p, err := s.st.Prompt(promptID)
	if err != nil {
		return nil
	}
	revs, _ := s.st.Revisions(p.Part)
	for _, v := range slices.Backward(revs) {
		_, lyrics := gen.SplitSong(v.Text)
		var lines []string
		for l := range strings.SplitSeq(lyrics, "\n") {
			if l = strings.TrimSpace(l); l != "" && l[0] != '[' && len(lines) < 3 {
				lines = append(lines, l)
			}
		}
		if len(lines) > 0 {
			out = append(out, strings.Join(lines, " / "))
		}
	}
	return out
}

// albumTries is how often the chat model may try a song: it can be out of memory for a moment, or forget the lyrics.
const albumTries = 3

var albumPause = 5 * time.Second

// writeSong asks the chat model for a song of an album.
func (r *runner) writeSong(ctx context.Context, promptID int64, sp ai.Spec) (text string, err error) {
	sp.Others = r.s.albumSongs(promptID)
	for try := 1; ; try++ {
		if text, err = r.chat(ctx, sp); err == nil {
			style, lyrics := gen.SplitSong(text)
			text, err = ai.AlbumSong(sp, style, lyrics)
		}
		if err == nil || ctx.Err() != nil || try == albumTries {
			return text, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(albumPause):
		}
	}
}

// deliverSong keeps a song of an album as a revision, and has it sung.
func (s *Server) deliverSong(job store.Job, sp ai.Spec, text string) error {
	x, err := s.st.Source(sp.SourceID)
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("the old song is no longer in the source media")
	} else if err != nil {
		return err
	}
	name := s.albumPreset()
	if name == "" {
		return errors.New("there is no model preset with " + setup.MusicModel + " any more")
	}
	_, lyrics := gen.SplitSong(text)
	p, err := s.st.Prompt(job.PromptID.Int64)
	if err != nil {
		return err
	}
	v, err := s.st.AddRevision(p.Part, text, "ai", fmt.Sprintf("song %d of %d", sp.Track, sp.Tracks))
	if err != nil {
		return err
	}
	seed, preset := gen.RandomSeed(), s.cfg().Presets[name]
	song := gen.Spec{RevisionID: v.ID, PresetName: name, Seed: &seed, Seconds: gen.CoverSeconds(x.Length), SourceID: x.ID, Audios: []int64{x.ID},
		Cover: albumCovers[(sp.Track-1)%len(albumCovers)]}
	img := store.Image{}
	if o := x.OriginOf(); o != nil { // while it is there, it knows its language
		img, _ = s.st.Image(o.Drip)
	}
	if code, _ := songLanguage(preset, img, lyrics); lyrics != "" && code != preset.Language {
		song.Override = &gen.Override{Language: code}
	}
	if _, err := s.st.Enqueue(store.LaneBackground, []store.NewJob{{PromptID: v.PromptID, Params: song}}); err != nil {
		return err
	}
	s.poke()
	return nil
}

// songLanguage is that of some lyrics: by their letters where these tell it, else what the model of the song was told, else that of
// the model preset. The second one is its name for the chat model, which never gets a line of the song to see it: it would write about that.
func songLanguage(p config.Preset, img store.Image, lyrics string) (code, name string) {
	for _, r := range lyrics {
		switch {
		case unicode.Is(unicode.Hangul, r):
			code = "ko"
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			code = "ja"
		case unicode.Is(unicode.Han, r):
			if code == "" { // Japanese has them too
				code = "zh"
			}
			continue
		case strings.ContainsRune("іїєґ", r):
			code = "uk"
		case unicode.Is(unicode.Cyrillic, r):
			if code == "" {
				code = "ru"
			}
			continue
		case unicode.Is(unicode.Greek, r):
			code = "el"
		case unicode.Is(unicode.Hebrew, r):
			code = "he"
		case unicode.Is(unicode.Devanagari, r):
			code = "hi"
		default:
			continue
		}
		break
	}
	if code != "" {
		return code, config.LanguageName(code)
	}
	if code = mlx.SoundLanguage(img.Request); code != "" {
		return code, config.LanguageName(code)
	}
	for code, letters := range letterLanguages {
		if strings.ContainsAny(strings.ToLower(lyrics), letters) {
			return code, config.LanguageName(code)
		}
	}
	return p.Language, config.LanguageName(cmp.Or(p.Language, config.Languages[0].ID))
}

// letterLanguages are letters that, among the languages of ACE-Step, hardly any other one has.
var letterLanguages = map[string]string{"cs": "ěřů", "sk": "ľĺŕ", "pl": "łąęśźż", "hu": "őű", "tr": "ğı", "vi": "ơưạ", "pt": "ãõ", "es": "ñ¿¡", "de": "ß", "ro": "ățș"}

// albumFailed says why there will be no album, "" = it is still being made: once the first song could not be sung, or nothing is
// left to be done. Asked only while no song is there.
func (s *Server) albumFailed(promptID int64) (string, error) {
	jobs, err := s.st.RecentJobs(100)
	if err != nil {
		return "", err
	}
	left, err := s.st.PromptJobs(promptID)
	if err != nil {
		return "", err
	}
	why := ""
	for _, j := range jobs {
		if j.PromptID.Int64 != promptID || j.State != store.JobFailed {
			continue
		}
		if j.Lane != store.LaneChat {
			return capitalize(j.Error), nil
		}
		why = capitalize(j.Error)
	}
	if len(left) > 0 {
		return "", nil
	}
	return cmp.Or(why, "The album was cancelled."), nil
}
