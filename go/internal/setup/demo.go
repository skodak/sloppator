package setup

import (
	"context"
	"embed"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// demoSizes are how many images and videos there are of each.
type demoSizes struct {
	example, beach, edits, videos int
	redraw                        bool
	scenes                        []int // of demoScenes
}

// The small demo is ready in about 5 minutes on a fast Mac. The big one takes half an hour or more, for people
// who want to see what a stash in use looks like.
var (
	demoSmall = demoSizes{example: 1, beach: 8, edits: 1, videos: 1, scenes: []int{10, 1, 9, 0, demoThief, demoFloat, demoCaptain, demoStar}}
	demoBig   = demoSizes{example: 4, beach: 78, edits: 3, videos: 2, redraw: true, scenes: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}} // 79 with the redraw, as in the chat
)

const demoSize = "1024x768"

const demoBegin = `Holiday photo: a chubby brushtail possum with thick grey-brown fur, a cream belly, tall rounded ears, a pink nose, big dark eyes and a bushy black tail, on a sunny New Zealand beach.

`

const demoEnd = `

Golden sand, blue sea, soft hills behind. Bright, funny, photorealistic.`

// Scenes with a use of their own, and the order of the collection.
const (
	demoThief   = 4
	demoFloat   = 5
	demoCaptain = 7
	demoStar    = 11
)

var demoStory = []int{10, 9, 1, 2, demoStar, 0, demoFloat, 6, demoThief, 3, 7, 8}

// demoScenes are the revisions of the beach prompt; the last one stays in the editor.
var demoScenes = []string{
	`It surfs a small green wave on a wooden board, arms out, fur wet and flying, screaming with joy.`,
	`It stands proudly beside a huge sandcastle with a tiny flag, holding a plastic spade.`,
	`It sits in a folding chair under a yellow umbrella, reading a newspaper upside down.`,
	`It is buried in the sand up to its neck and does not look happy about it. A seagull stands next to it.`,
	`It runs away with a stolen paper bag of fish and chips, three angry seagulls right behind it.`,
	`It floats on a pink inflatable flamingo in shallow water, sipping a green drink with a straw.`,
	`It wears a lifeguard whistle and sits on a high wooden lifeguard chair, looking through binoculars.`,
	`It stands in a small wooden rowing boat that floats on the calm sea, water all around it, wearing a captain's hat and saluting.`,
	`It plays a ukulele beside a small campfire on the beach at sunset, eyes closed, singing.`,
	`It does yoga on a purple mat, standing on one leg, deeply concentrated.`,
	`It drives a small red beach buggy through the sand, both paws on the wheel, ears blown back.`,
	`It lies on a striped towel in red heart-shaped sunglasses, holding an ice cream that is melting down its paw, and looks very pleased with itself.`,
}

// DemoModel is a model the demo has use for and mlx-serve has none of its kind.
type DemoModel struct {
	ID, Size, For string
	Needed        bool // nothing goes without it
}

// DemoMissing are the small models to download for a demo with everything in it.
func DemoMissing(info mlx.Info) (out []DemoModel) {
	c := Choose(info)
	if c.Default == "" {
		out = append(out, DemoModel{ImageModel, "~11GB", "images", true})
	}
	if len(videoModels(info)) == 0 {
		out = append(out, DemoModel{VideoModel, "~32GB", "videos", false})
	}
	if c.Default != "" && c.Sound == "" {
		out = append(out, DemoModel{SoundModel, "~2GB", "sounds", false})
	}
	if c.Default != "" && c.Music == "" {
		out = append(out, DemoModel{MusicModel, "~6GB", "songs", false})
	}
	if c.Chat == "" {
		out = append(out, DemoModel{ChatModel, "~9GB", "chats and Ask AI", false})
	}
	return out
}

// DemoFill is Fill for the demo, whose config may be a copy: it also gets what came to mlx-serve since.
func DemoFill(cfg *config.Config, info mlx.Info) (*config.Config, error) {
	cfg, err := Fill(cfg, info)
	if err != nil {
		return cfg, err
	}
	return cfg.Update(func(n *config.Config) error {
		n.Paused = false
		if n.Chat.Model == "" {
			n.Chat.Model = chooseChat(info)
		}
		if ids := videoModels(info); len(ids) > 0 && len(n.PresetsFor(config.Video)) == 0 {
			name := Name(ids[0], n.Presets)
			n.Presets[name] = config.Preset{Media: config.Video, Model: ids[0]}
			n.SetDefault(config.Video, name)
		}
		if c := Choose(info); c.Sound != "" && len(n.PresetsFor(config.Audio)) == 0 {
			name := Free(c.Sound, n.Presets)
			n.Presets[name] = c.Presets[c.Sound]
			n.SetDefault(config.Audio, name)
		}
		if c := Choose(info); c.Music != "" && len(n.PresetsFor(config.Music)) == 0 {
			name := Free(c.Music, n.Presets)
			n.Presets[name] = c.Presets[c.Music]
			n.SetDefault(config.Music, name)
		}
		if c := Choose(info); c.Speech != "" && len(n.PresetsFor(config.Speech)) == 0 {
			name := Free(c.Speech, n.Presets)
			n.Presets[name] = c.Presets[c.Speech]
			n.SetDefault(config.Speech, name)
		}
		return nil
	})
}

// DemoRun is a demo that has begun: some of it needs images that are not made yet.
type DemoRun struct {
	cfg    *config.Config
	st     *store.Store
	size   demoSizes
	folder int64
	secret int64                   // the folder that nobody should open, for the archive too
	beach  int64                   // the prompt with all the scenes
	revs   map[int]int64           // its revisions, by the scene
	Queued int                     // how many images there are to begin with
	Album  func(store.Image) error // makes an album of a song, if it can (nil = no)
}

// Demo fills a stash with prompts and queues their images, for people who want to see Sloppator at
// work, a small one or a big one. Only one without prompts is filled, else it is nil. The rest is up to Follow.
func Demo(cfg *config.Config, st *store.Store, big bool) (*DemoRun, error) {
	if n, err := st.PromptCount(); err != nil || n > 0 {
		return nil, err
	}
	f, err := st.CreateFolder(0, "Holiday photos")
	if err != nil {
		return nil, err
	}
	d := &DemoRun{cfg: cfg, st: st, size: demoSmall, folder: f.ID, revs: map[int]int64{}}
	if big {
		d.size = demoBig
	}
	var jobs []store.NewJob
	id, revs, err := d.prompt("Experiments", config.Image, store.ExampleText)
	if err != nil {
		return nil, err
	}
	jobs = append(jobs, d.images(id, revs, d.size.example)...)
	// There from the start, so that people wonder.
	secret, err := st.CreateFolder(f.ID, "Do not open")
	if err != nil {
		return nil, err
	}
	d.secret, d.folder = secret.ID, secret.ID
	id, revs, err = d.prompt("Aaah!", config.Image, demoShower)
	d.folder = f.ID
	if err != nil {
		return nil, err
	}
	jobs = append(jobs, d.images(id, revs, 1)...)
	var texts []string
	for _, i := range d.size.scenes {
		texts = append(texts, demoBegin+demoScenes[i]+demoEnd)
	}
	if d.beach, revs, err = d.prompt("Beach possums", config.Image, texts...); err != nil {
		return nil, err
	}
	for i, scene := range d.size.scenes {
		d.revs[scene] = revs[i]
	}
	jobs = append(jobs, d.images(d.beach, revs, d.size.beach)...)
	if _, err := st.Enqueue(store.LaneBackground, jobs); err != nil {
		return nil, err
	}
	d.Queued = len(jobs)
	return d, demoTalk(st)
}

// demoChats are chats written by hand, so that they need no model and show what to ask: "# title",
// "> id of the mate", then "## Question" and "## Answer" in turns. The last file is the newest chat.
//
//go:embed demochats/*.md
var demoChats embed.FS

// demoAuthor stands under the answers in the place of a model.
const demoAuthor = "written for the demo"

func demoTalk(st *store.Store) error {
	files, err := demoChats.ReadDir("demochats")
	if err != nil {
		return err
	}
	for _, f := range files {
		b, err := demoChats.ReadFile("demochats/" + f.Name())
		if err != nil {
			return err
		}
		parts := strings.Split(string(b), "\n## ")
		title, mate, _ := strings.Cut(parts[0], "\n> ")
		c, err := st.CreateChat(strings.TrimPrefix(title, "# "), strings.TrimSpace(mate))
		if err != nil {
			return err
		}
		for _, p := range parts[1:] {
			who, text, _ := strings.Cut(p, "\n")
			text = strings.TrimSpace(text)
			if who == "Question" {
				_, err = st.AddChatMessage(c.ID, store.RoleUser, text)
			} else {
				_, err = st.AddChatAnswer(c.ID, text, demoAuthor)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *DemoRun) prompt(title, media string, texts ...string) (id int64, revs []int64, err error) {
	p, err := d.st.CreatePromptFor(d.folder, media)
	if err != nil {
		return 0, nil, err
	}
	for _, text := range texts {
		v, _, err := d.st.SaveText(p.Part, text, "edit", "")
		if err != nil {
			return 0, nil, err
		}
		revs = append(revs, v.ID)
	}
	return p.ID, revs, d.st.UpdatePrompt(p.ID, title)
}

// images are n jobs. The revisions take turns, so that every scene is there soon.
func (d *DemoRun) images(id int64, revs []int64, n int) (jobs []store.NewJob) {
	for i := range n {
		jobs = append(jobs, d.job(id, gen.Spec{RevisionID: revs[i%len(revs)], PresetName: d.cfg.DefaultName(config.Image), Size: demoSize}))
	}
	return jobs
}

func (d *DemoRun) job(id int64, sp gen.Spec) store.NewJob {
	seed := gen.RandomSeed()
	sp.Seed = &seed
	return store.NewJob{PromptID: id, Params: sp}
}

// Follow makes what needs finished images, as they come: a collection, an edit, a bigger one, a video,
// an archive, an album. changed is called after each. When Sloppator stops before the end, the rest is not made.
// It returns when all is done.
func (d *DemoRun) Follow(ctx context.Context, changed func()) error {
	if err := d.follow(ctx, changed); err != nil {
		return err
	}
	// And then until the queue is empty, twice in a row, as a job can move on between the two questions.
	for empty := 0; empty < 2; {
		running, err := d.st.RunningJobs()
		if err != nil {
			return err
		}
		waiting, err := d.st.QueuedJobs()
		if err != nil {
			return err
		}
		if empty++; len(running)+len(waiting) > 0 {
			empty = 0
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(demoPoll):
		}
	}
	return nil
}

func (d *DemoRun) follow(ctx context.Context, changed func()) error {
	scenes, err := d.scenes(ctx)
	if err != nil {
		return err
	}
	at := func(i int) (store.Image, bool) { img, ok := scenes[d.revs[i]]; return img, ok } // a scene that is not in it: none
	c, err := d.st.CreateCollection(d.folder, "A day at the beach")
	if err != nil {
		return err
	}
	var story []int64
	for _, i := range demoStory {
		if img, ok := at(i); ok {
			story = append(story, img.ID)
		}
	}
	if _, err := d.st.AddToCollection(c.ID, story); err != nil {
		return err
	}
	if len(story) > 3 {
		if err := d.st.SetFlags(story[1:4], true); err != nil {
			return err
		}
	}
	changed()

	var made []int64 // prompts with something for the archive
	if img, ok := at(demoStar); ok {
		if err := d.st.SetFavorite(img.ID, true); err != nil {
			return err
		}
		if d.size.redraw {
			strength := 0.3
			if _, err := d.st.Enqueue(store.LanePriority, []store.NewJob{d.job(d.beach, gen.Spec{Origin: gen.Redraw, SourceImageID: img.ID,
				Size: "1536x1152", Strength: &strength})}); err != nil {
				return err
			}
		}
		id, err := d.edit(img)
		if err != nil {
			return err
		}
		made = append(made, id)
		changed()
	}
	if img, ok := at(demoFloat); ok && len(d.cfg.PresetsFor(config.Video)) > 0 {
		id, err := d.video("Flamingo incident", demoFlamingo, img, d.size.videos)
		if err != nil {
			return err
		}
		made = append(made, id)
		// All ready but the video: that is for the user, to press Generate and watch.
		if img, ok := at(demoCaptain); ok {
			id, err := d.video("Final possum", demoFinal, img, 0)
			if err == nil {
				err = d.secondPart(id)
			}
			if err != nil {
				return err
			}
		}
		changed()
	}

	if len(d.cfg.PresetsFor(config.Audio)) > 0 {
		if err := d.sounds("Roof at 3 am", config.Audio, demoRoof, 4); err != nil {
			return err
		}
		changed()
	}
	if len(d.cfg.PresetsFor(config.Speech)) > 0 {
		if err := d.sounds("Night shift report", config.Speech, demoReport, 1); err != nil {
			return err
		}
		changed()
	}
	var ballad int64
	if len(d.cfg.PresetsFor(config.Music)) > 0 {
		if ballad, err = d.song("Ballad of the biscuit tin", demoBallad); err != nil {
			return err
		}
		changed()
	}

	a, err := d.st.CreateArchive(d.secret, "Evidence")
	if err != nil {
		return err
	}
	keep := func(img store.Image, name string) error {
		item, err := d.st.CopyToArchive(a.ID, img)
		if err == nil && name != "" {
			err = d.st.RenameArchiveFile(item.ID, name)
		}
		changed()
		return err
	}
	if img, ok := at(demoThief); ok {
		if err := keep(img, "The suspect"); err != nil {
			return err
		}
	}
	for _, id := range made {
		imgs, err := d.finished(ctx, id, func([]store.Image) bool { return false })
		if err != nil {
			return err
		}
		if len(imgs) > 0 {
			if err := keep(imgs[0], ""); err != nil {
				return err
			}
		}
	}
	if ballad != 0 && d.Album != nil {
		songs, err := d.finished(ctx, ballad, func(songs []store.Image) bool { return len(songs) > 0 })
		if err != nil || len(songs) == 0 {
			return err
		}
		if err := d.Album(songs[0]); err != nil {
			return err
		}
		changed()
	}
	return nil
}

// scenes waits for an image of every scene, or until no more are coming.
func (d *DemoRun) scenes(ctx context.Context) (map[int64]store.Image, error) {
	first := func(imgs []store.Image) map[int64]store.Image {
		m := map[int64]store.Image{}
		for _, img := range imgs {
			if was, ok := m[img.RevisionID]; !ok || img.ID < was.ID {
				m[img.RevisionID] = img
			}
		}
		return m
	}
	imgs, err := d.finished(ctx, d.beach, func(imgs []store.Image) bool { return len(first(imgs)) >= len(d.revs) })
	return first(imgs), err
}

// demoPoll is how often finished looks.
var demoPoll = 2 * time.Second

// finished waits until there are enough images of a prompt, or no more are waiting.
func (d *DemoRun) finished(ctx context.Context, id int64, enough func([]store.Image) bool) ([]store.Image, error) {
	for {
		// The jobs first: an image is stored before its job ends.
		jobs, err := d.st.PromptJobs(id)
		if err != nil {
			return nil, err
		}
		imgs, err := d.st.Images(id)
		if err != nil {
			return nil, err
		}
		if len(jobs) == 0 || enough(imgs) {
			return imgs, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(demoPoll):
		}
	}
}

func (d *DemoRun) edit(img store.Image) (int64, error) {
	p, err := d.st.CreateEmptyPrompt(d.folder)
	if err != nil {
		return 0, err
	}
	start, err := d.st.SourceFromImage(p.Part, img.ID, 0)
	if err != nil {
		return 0, err
	}
	v, _, err := d.st.SaveText(p.Part, "Put a big straw hat with a red ribbon on the possum's head. Keep everything else the same.", "edit", "")
	if err != nil {
		return 0, err
	}
	var jobs []store.NewJob
	for range d.size.edits {
		jobs = append(jobs, d.job(p.ID, gen.Spec{Origin: gen.Edit, SourceID: start.ID, RevisionID: v.ID,
			PresetName: d.cfg.DefaultName(config.Image), Size: gen.SizeLike(start.Size())}))
	}
	if _, err := d.st.Enqueue(store.LanePriority, jobs); err != nil {
		return 0, err
	}
	return p.ID, d.st.UpdatePrompt(p.ID, "Same possum, new hat")
}

const demoShower = `A chubby brushtail possum with thick, soaking wet grey-brown fur, a cream belly, tall rounded ears, a pink nose, big dark eyes and a bushy black tail takes a shower under a small waterfall in a green New Zealand forest.

It wears a pink shower cap and holds a wooden back brush, with soap foam on its shoulders. It has just noticed the camera and stares at it, shocked and very offended, its mouth open.

Ferns and mossy rocks around it, water splashing, a yellow rubber duck in the pool. Soft daylight. Funny, detailed, photorealistic.`

const demoFlamingo = `A possum floats on a pink inflatable flamingo in shallow sea water, holding a green drink.

It takes a slow sip through the straw and looks around, very pleased. Then a small wave lifts the flamingo, and the possum holds on to its neck, worried.

The camera stays still. Gentle waves, distant seagulls, a slurp from the straw.`

const demoFinal = `A possum in a captain's hat stands at the back of a small rowing boat on a calm sea and salutes.

It holds the salute, very serious. Then it slowly lowers the paw and turns its head to the horizon, while the boat drifts gently and its tail sways behind it.

The camera stays still. Soft waves against the wood, a creak of the boat, one distant seagull, a ship's bell at the end.`

const demoLeak = `A possum in a captain's hat stands at the back of a small rowing boat on a calm sea and salutes.

It hears a gurgle, looks down between its feet and freezes. Then it looks up again and goes on saluting, much more worried than before, while the boat sinks a little lower.

The camera stays still. A slow gurgle of water, soft waves, a ship's bell at the end.`

const demoRoof = `A brushtail possum hisses and growls, then runs over a corrugated iron roof and knocks over a metal bucket. Night, close, no music.`

const demoReport = `Good evening. This is the possum on duty. One roof was crossed, twice. One rubbish bin was inspected, and found to be excellent. The biscuits are gone. That is all.`

// sounds makes a prompt for sounds or speech and queues n of it.
func (d *DemoRun) sounds(title, media, text string, n int) error {
	id, revs, err := d.prompt(title, media, text)
	if err != nil {
		return err
	}
	var jobs []store.NewJob
	for range n {
		jobs = append(jobs, d.job(id, gen.Spec{RevisionID: revs[0], PresetName: d.cfg.DefaultName(media)}))
	}
	_, err = d.st.Enqueue(store.LanePriority, jobs)
	return err
}

// secondPart gives a video prompt one more part, from the same image. The first stays the one to begin with.
func (d *DemoRun) secondPart(id int64) error {
	p, err := d.st.Prompt(id)
	if err != nil {
		return err
	}
	if err := d.st.RenamePart(p.Part, "The salute"); err != nil {
		return err
	}
	two, err := d.st.AddPart(p.Part, true)
	if err != nil {
		return err
	}
	if err := d.st.RenamePart(two, "The leak"); err != nil {
		return err
	}
	if _, _, err := d.st.SaveText(two, demoLeak, "edit", ""); err != nil {
		return err
	}
	_, _, err = d.st.SaveText(p.Part, demoFinal, "edit", "")
	return err
}

const demoBallad = `slow country ballad, acoustic guitar, brushed drums, harmonica, sad deep male voice

[verse]
Midnight on the veranda, the moon is hanging low
I smelled a tin of biscuits, a mile or so ago

[chorus]
Oh, the lid came off so easy, the crumbs went everywhere
Now they've put a brick on top of it, and it isn't really fair`

// song makes a music prompt and queues one song of it.
func (d *DemoRun) song(title, text string) (int64, error) {
	p, err := d.st.CreatePromptFor(d.folder, config.Music)
	if err != nil {
		return 0, err
	}
	v, _, err := d.st.SaveText(p.Part, text, "edit", "")
	if err != nil {
		return 0, err
	}
	if _, err := d.st.Enqueue(store.LanePriority, []store.NewJob{d.job(p.ID, gen.Spec{RevisionID: v.ID, PresetName: d.cfg.DefaultName(config.Music)})}); err != nil {
		return 0, err
	}
	return p.ID, d.st.UpdatePrompt(p.ID, title)
}

// video makes a prompt that begins with img, and queues n videos of it.
func (d *DemoRun) video(title, text string, img store.Image, n int) (int64, error) {
	id, revs, err := d.prompt(title, config.Video, text)
	if err != nil {
		return 0, err
	}
	p, err := d.st.Prompt(id)
	if err != nil {
		return 0, err
	}
	start, err := d.st.SourceFromImage(p.Part, img.ID, 0)
	if err != nil {
		return 0, err
	}
	var jobs []store.NewJob
	for range n {
		jobs = append(jobs, d.job(id, gen.Spec{RevisionID: revs[0], PresetName: d.cfg.DefaultName(config.Video), SourceID: start.ID,
			Size: gen.VideoSizeLike(start.Size(), d.cfg.SizeList()), Seconds: gen.DefaultSeconds}))
	}
	_, err = d.st.Enqueue(store.LanePriority, jobs)
	return id, err
}
