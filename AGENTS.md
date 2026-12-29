# Sloppator: notes for agents (and the odd human)

Single-user web UI for making images, videos and sounds with
[mlx-serve](https://github.com/ddalcu/mlx-serve): write prompts, keep every revision,
generate many seeds cheaply, keep the good ones, rerun the weak ones later.
Go, SQLite, htmx, some plain JavaScript. This file holds the rules, the design and
the plan; keep it true when you change something it describes.

## Rules

- **Never lose the user's data.** A stash (below) is never wiped, only the demos, by `--demo-remove` and after a question. A change of
  `schema.sql` needs a step in `go/internal/store/upgrade.go`; a released step
  is never edited. A database without our mark (`appID`) is refused and left as it is.
  A column that holds one of a few words gets no CHECK if words may be added later: they are listed in `words` of `store/doctor.go`, a new one goes there.
- **Never lose the way back.** A feature that copies or makes something from something else records its lineage (below).
- **A database in use is never copied as a file**: `VACUUM INTO`, as `--backup` does.
- **Never test on the default stash.** Use `--stash=` with a scratch folder, or
  a scratch `HOME`, its own `web.listen` port and a fake mlx-serve. Try schema
  upgrades on a copy of a real database.
- **Prompt text is sacred.** No trimming, reflowing or normalizing between
  editor and model: one line break changes the image. The only conversion is
  `\r\n` to `\n` where text enters.
- **History is immutable.** Revisions are only added (or deleted by the user);
  an image records everything it was made from, so later edits of presets
  or prompts never change what an old image says.
- **Nothing inline in HTML.** The CSP forbids inline script and style. Set CSS
  variables from a script when a value is dynamic.
- **No build step, no CDN, no new JavaScript library** without asking. Same for
  new Go modules; pure Go only (no cgo).
- Linux and macOS, both required. No Windows.
- **No fetching from the internet.** Sloppator talks only to mlx-serve (and the browser to
  Sloppator). Things from elsewhere come in as files or pasted text.
- **Images carry no metadata.** Nothing about how one was made goes into its file: no
  prompt, seed or model. The uuid of its name is the only link back, into the stash.
  `store/cleanpng.go` drops every chunk a picture does not need, whatever mlx-serve sends,
  and again before an image goes to mlx-serve: models are to look, not to read. Uploads
  are drawn anew (`pic`), so no picture passes for a photo of some camera or phone.
- Leave committing to the user unless asked.
- **A new feature may earn a slogan.** When one is done, ask the user whether it deserves a line
  in `static/slogans.txt`. New lines go at the end, never sorted: read in order, the file is a changelog.

## Commands

    make build      # bin/sloppator
    make install    # build, and link it into ~/.local/bin
    make test vet fmt-check
    make build-static   # dist/: Linux amd64/arm64, macOS arm64, with LICENSE and NOTICE

A release is one button on GitHub: Actions, Release, Run workflow (`.github/workflows/release.yml`). It tests on Linux and
macOS, makes the tag (the version typed, only v0.0.X for now), builds and publishes with checksums and a signed note of the commit.
Never upload files built elsewhere.

A new or updated Go module, or htmx: update `NOTICE` with its license. mlx-serve (MIT) is in it for pieces taken from its source. `LICENSE` and `NOTICE`
are copied to `go/internal/webui/static/*.txt`, so that a program passed around alone has them
(Settings, About); a test compares them.

## Code

    go/cmd/sloppator/    the command: --web, --demo, --demo-big and --demo-remove (demo.go: a stash of its own beside the usual one, `~/.sloppator-demo`, with one of everything, see setup/demo.go: a new feature belongs in it), the settings --password, --listen, --hosts, --api and --api-key (password.go asks for them), the sandbox of mlx-serve (sandbox.go), --stash, --doctor (checks in store/doctor.go, read-only), --backup (store/backup.go)
    go/internal/config/  config.json: reading, and changing it from Settings (edit.go)
    go/internal/safefile/  writes a file whole or not at all, also when the machine stops: use it for all the user would miss
    go/internal/setup/   the first models of a new stash, the demo
    go/internal/store/   SQLite, image and archive files, jobs, upgrades; all the SQL is here
    go/internal/pic/     image files the user brings: limits, upright photos
    go/internal/clip/    video files: H.264, FLAC and MP4 from raw frames and sound; reads its own back, joins them (join.go) and decodes them (decode.go); FLAC files of sounds, and their picture (sound.go)
    go/internal/mlx/     HTTP client of mlx-serve (images, videos, sounds, chat)
    go/internal/gen/     one image: preset + prompt to request, redraw, regenerate; one video (video.go), one sound (sound.go, speech.go)
    go/internal/ai/      chat tasks and their instruction files
    go/internal/webui/   server, auth, events, queue runner, handlers, templates, static

In `webui`, a topic has the same name in Go, `templates/` and `static/js/` where it has all three. `http.go` has the small helpers of
the handlers, `undo.go` the Undo of deletes (one list for each kind of thing). The scripts are plain files that share their functions,
loaded in the order of `head.html`: what runs while they load may use only files before it (`live.js`). A new script goes there too.
What Esc closes, and in which order, is one list, `closable` in `keys.js`: a new panel gets a line there, not a handler of its own.

`mig:` events and `mig.` localStorage keys come from the old name (migwebui) and stay.

## Words

- **Stash**: one folder with everything: `config.json`, `password`, `instructions/`, `mates/`,
  `database.sqlite`, `prompts/`, `archives/`. Default `~/.sloppator`, another with `--stash=DIR` on any
  command. Cookies are named after the port and a mark from the password hash, so that the logins of two
  stashes do not replace each other.
- **Folder**: nested to any depth, ordered by hand. Only the model preset is inherited, one for each `media`
  (`folder_presets`, nearest set one wins). Names are unique among siblings, without `/`, 64 characters at most.
- **Prompt**: an item in a folder, addressed by id; the title is only for show. Has one part or more, source
  media, images and optionally its own model preset. `media` is set when it is made and never changes.
- **Part** (`store.Part`, `PartID`): a clip or page of a prompt, with its text, draft, marks and revisions. A prompt with one shows nothing of it. See Parts.
- **Sound prompt** (`media` `audio`), **music prompt** (`music`) and **speech prompt** (`speech`): everything made from one is a **sound**, a **song** or a **recording**, the words for people
  (`MediaWord`); also a row of `drips`. `Audio()` is any of them, `Music()` is a song, `Plays()` is these and videos. See Sounds.
- **Source media** (`store.Source`, table `sources`, `sources/<prompt id>/`): what the results of a prompt are made from. See below.
- **Edit**: an image prompt with images in use in its source media (`Prompt.Edits`), or an image made so (`origin`
  `edit`). Its text says what to change and does not describe the picture, so edits are left
  out where that is needed (redraw, another model preset, chats). No kind of prompt: the mark goes on and off at any time,
  and what is around the text follows (`sourcesdoes`). What an image is, only the image itself says.
- **Video prompt** (`media` `video`): everything made from it is a video, a row of `drips` like an image
  (`Image` in Go, `Video()` tells). It can have any number of source media, also none. See Videos.
- **Revision** ("rev7", or "2·7" in part 2; "version" is only for the program and the database): immutable text and selection (what it
  uses of the source media, and as what), with a source (`edit`, `ai`, `describe`, `copy`) and a note. Made by Save changes, by Generate
  when one of them differs and by Accept. Typing only autosaves the draft. See Selections.
- **Image**: belongs to one prompt and one revision. Its files are named by a UUIDv7,
  `prompts/<prompt id>/<uuid>.png` and `.thumb.jpg`; a video has `.mp4` and its first frame as `.png`,
  a sound `.flac` and its waveform as `.png`.
  Whatever moves or deletes one takes all of them (`allFiles`). One star per part; the first one picks the tile of the prompt.
- **Drip**: slang for anything a model made; **fresh**: nobody looked at it yet, **flagged**: see Flag. For
  talk, slogans and the slop pit; buttons, menus, Settings and the Go code say "image", as they must be
  clear at once. In the database it is the plain name (`drips`, `drip_id`).
- **Slop drip** (`slopdrip.go`): the shape in the corner of a drip, drawn from its uuid: green at the top
  left of a fresh one, dark at the top right of a flagged one. **Splash**: the same for a number of them,
  on prompts and folders; a click on it goes to the oldest one there. **Slop pit**: the row under the history with the fresh drips of all prompts.
- **Flag** (`store/flags.go`): puts an image into one ordered list of the whole stash, the Flagged page,
  which acts on all at once: collection, clear, "Regenerate…" with another model preset, to run
  overnight. More actions on many images go there.
- **Collection**: images of any prompts in reading order, to tell a story; an item of a folder like a
  prompt, with one row of positions for all (`folderItems`, `moveItem`). It only links. An image is in one
  at most once. No videos or sounds: images are read at one's own pace.
- **Archive**: copies of its own, to keep and to finish things. See Archives.
- **Model preset** (`Preset`): a model with its settings under a name, in `presets` of `config.json`:
  model, LoRAs, steps, guidance, negative prompt, colour. A LoRA in it is on, or **optional** (listed, to be
  switched on for a prompt). `media` says what it makes; a prompt offers only those for its own
  (`Config.PresetsFor`), `defaults` has one for each. "Image model" means only a model of mlx-serve.

## How it works

**Queue.** One stored queue (`jobs`) with two runners, each sending one request at a time: chat, and
images (lanes priority, then background). mlx-serve answers chat between the steps of an image, but makes
images one after another, so more runners would gain nothing. Without memory for both models (503
`out_of_memory`) the refused job waits until it can run alone (`gate.go`); refused even alone, as another
program uses mlx-serve, it is sent again for half an hour. But one that runs out of memory on the way (`mlx.ErrTooBig`) fails, unless a chat was running beside it: then it gets one more try alone. Within a lane, jobs of the same model run
together. Jobs found running at startup are queued again. Deleting an image drops the waiting jobs that
start from it, and Undo brings them back. Pause (`queue_paused` in the config, so it stays over a restart)
finishes the running image and makes no new ones; chat goes on. The running card is redrawn at every step:
it is a region of its own, and its buttons act on press, as a redraw under the pointer loses clicks. In the
history, every image to come is a gray tile in its revision (`.waitshot`, never `.thumb`), so that one sees
what still hangs on a revision before deleting it.

**Settings.** Nobody edits `config.json` by hand; Settings does, at once and without a restart
(`Config.Update`, which keeps what it does not know). Code reads `s.cfg()` each time and never keeps it.
Old copies (`config.json.bak`, `database.v*.bak`) and the history hold what was deleted since: About shows
them, and "Purge history…" deletes them, the Undos too, and compacts the database, as SQLite keeps deleted
text in free pages. Whatever else comes to keep deleted things belongs there. A page never waits for the
server: it shows the last answer and asks from the browser when that is old.

**Models.** Without model presets, `/` opens Settings, which asks `/v1/models` and makes a preset of every
model of `setup.go` that is there, the first in that list being the default. mlx-serve does not tell its
names for people, so `setup.Label` makes them from the ids of known families: a new model is a line there
and one in its test. What a model takes (marks, names, limits, modes, lengths) depends on its **family** (`config/family.go`), guessed from its id and set in the
model preset where that is wrong: ask `WorksLike`, never the id. So an LTX that says it is a MiniMax shows all of that UI. An API key is never sent to another address than its own. LoRAs are full paths on the
machine of mlx-serve, or aliases of a proxy such as mpd-llm, which lists them at `/v1/loras`; so only their
form is checked. Notes and trigger words of LoRAs are only shown, never put into a prompt. Renaming a model
preset renames it in folders, prompts and waiting jobs; images keep the old name. Sizes are one list for
all presets (`sizes`), never changed by an upgrade.

**Ask AI.** Writes, improves or describes; songs have instructions of their own (`song.md`), and those for HeartMuLa and YuE2, which
were trained on other forms of the style, are whole files too (`songFiles`): a change of the lyrics part goes into all three. An answer can take a day behind a long queue, so asking moves the
user nowhere and holds nothing up: the Ask field becomes one line, and the answer slides up from it
(`.peek`) or shows on the full page beside the text, as a diff against the text as it is now. Nothing but
Discard, Accept or "Generate my text" ends it, and those have Undo. Accept saves unsaved edits as a
revision first. Calls are stateless, the fixed instructions first, for the prefix cache of mlx-serve. They
are built in (`ai/instructions/`); a file of the same name in the stash's `instructions/` replaces one, and
Sloppator writes none there, so that a better built-in one reaches every stash. Reasoning is off and no
temperature is sent, unless Settings say so.
Ready-made requests (`ai/requests.md`) and the user's own (`instructions/requests.md`) are under `# Prompts`,
`# Edits` or `# Songs`, each `## Name` with its text. Those for prompts fill the Ask field, those for edits are
finished instructions and go into the editor. Titles and notes take the first line of a request.
Every answered or failed question is recorded (`asks`) with what became of it; it outlives its prompt, but
without the texts. The Ask field suggests from these, never from the ready-made requests.

**Generating.** What is typed beside Generate (seeds, count, `gen.Override` for steps, LoRAs and so on)
stays with its prompt until the browser tab closes (`sessionStorage`), and applies also while its fields
are closed; a line there always says what will be sent. An image comes to the stage by itself only if it
was the one image in the queue and the user has done nothing since (`mig:await`): who does something else
is not interrupted, and listening to a song counts: what plays stays on the stage (`filmPlays`). What was really queued is seen
to go: a shadow of the button flies to the queue (`flyToQueue`).

**Fork prompt.** (`likeimage.go`) The way to go on in a new prompt, for images, edits and videos: right after the old one, with
the text, model preset, settings and seed of a result filled in, so that Generate gives that very one again, and it says what cannot be kept.
The panel offers what goes along into the source media (`store.Take`): ticked is what the result was made from, in the order of its numbers and
used as it was then, whatever the marks say now; then the other source media, and the history. A video ticked there is what the next
one begins with. A deleted source is found again by its lineage. It is also on the page of a revision, where nothing may be made yet:
with its text, the source media it uses, and what stands beside Generate.

**Making an image again.** The new images belong to the image's revision, however old. Both kinds refuse
what would only repeat the picture. An edit is made again as the same change of the same image, while that
is there.

- **Redraw** (`gen.Redraw`) is image-to-image from the PNG, in another size or with other models. In another
  shape mlx-serve cuts off the edges, it never stretches. "Single ticket": one redraw with a strength;
  "Pixel bumps": a row of growing sizes, 32 px apart, as Qwen-Image snaps to that; "New seeds": often
  rubbish. No chain of redraws, each from the one before: it only gets worse.
- **Generate image** (`gen.Regenerate`) is the stored request again with other seeds, LoRA strengths,
  settings or another model preset.

**Source media.** (`store/sources.go`, `webui/sources.go`, `sources.js`) Copies with files of their own, below the history, so
that nothing they came from has to stay. All ways in (dropped from the history, the slop pit or the computer, "Add…", the brush, the
film icon, "Edit this one next", "Continue this video") end in `AddSource`. The same thing can be there more than once, and has to be when it is needed twice (a loop,
picture and sound of one clip); only "Edit this one next" takes the copy that is there. What lies there and what the next result does with it are two things.
**There is one set of marks for all models** (`Use.As`, for each part): unused, picture (of a clip one frame), video, sound. A model changes neither them nor what can be chosen, only what they are
called (`gen.CallNames`): `<Picture n>`, or "Start" and "End" with **FLV** models, which take a first and a last picture (LTX, FL2VA), unlike **REF** models, which follow them (`TakesPictures`: REF2VA, FastH3). What the model does not like Generate refuses and says why (`gen.CheckSources`): **nothing is left out silently**.
What is added is used at once, a clip as a picture, for speech and music as a sound. Their order is the user's, and
the only one: the names `<Picture n>` follow it, also in old texts. Requests name them as `{"source_id": N}`; `{"drip_id": N}` in older ones can be a source too,
as start images were drips of a revision 0 and kept their ids. For the same reason a lineage calls a source `made: "start"`.
Deleting one drops the waiting jobs that need it, and Undo brings them back.
An **empty place** (a row with `uuid` NULL) has marks like any other and is filled by a drop, or from "Add…". With FLV models an empty first picture means no start, so that the second is an end alone;
everywhere else a used empty place is refused, as a model cannot skip a number.
A **label** (`Source.Label`) is what the user calls one, and stays when a place is filled; without it the name shows that it has by itself (a file, or prompt and revision). A name given in an archive
comes along as one (`ownName`), and that of its part with a result. Never sent to a model, never in a lineage.
Dropped beside a source a result is added, **on the middle of one it replaces that** (`ReplaceSource`), and the tile says so before the drop, while beside one the others move aside (as all tiles do when one is dragged between them), so that the two are never mixed up: place, mark and label stay, the file is a new source, the old one is deleted like any.
Undo takes the new one away again, but only unmarks it when something was made from it meanwhile. The **★** on a source says that the result it is a copy of is starred now: looked up by the lineage, never stored, and it does nothing else.
**Selections.** (`store/selection.go`, `webui/selection.go`) The marks are those of the draft of a part (`prompt_parts.usesjson`); a revision keeps its own (`usesjson`), each with its place, file, frame and lineage.
Changed marks are unsaved like changed text (`promptRemarked`), so the current revision of every part follows a source that is replaced or fills a place (`followSlot`), older ones never. A **place**
(`Source.Slot`) is the id of the first source there and goes over to what replaces it. A deleted source is no unsaved change, as Revert could never end it, but the next Generate makes a new
revision without it. In revisions from before this it can be **unknown** (NULL): then the marks of now are used. More results of an older revision use its own selection, and are refused when something of it is gone.
Whoever makes a revision has the sources there first (`addRevision` reads the marks), or calls `NoteSelection` after.
**Restore revision** puts text and selection into the draft. When something was replaced or deleted and can be copied again from its original (`OriginalOf`), there are two buttons: "same places" uses what is there now,
"same files" makes the copy beside it, or in its old place if that is free. Another copy of the same thing counts as the same file (`Selected.Is`). Cmd+Z brings no marks back, so Restore and Revert have an Undo (`Before`).

A video there is a whole copy, but most models can only use one frame of it, as a picture (`Use.Frame`, counted from 1). The browser makes the PNG of the
frame (`saveFrame`, `<uuid>.f<n>.png`), also for a clip just added (`data-needframe`). A job and a result name the frame they use, and its
PNG stays when another one is chosen (`SetFrame`), as does that of a revision.

**Parts.** (`store/parts.go`, `webui/parts.go`, table `prompt_parts`) For films of several clips and for manga, so that nothing has to be copied between
prompts: a prompt has ordered parts, a clip or a page each. Every prompt has one, and one with a single part looks as if there were none: everything about parts shows from the second.
Text, draft, marks, revisions, answer of Ask AI, star, seeds, length and an optional name belong to the **part**; title, folder, model preset and source media to the **prompt**: clips
must match to be stitched. Sounds have no parts (`AddPart` refuses). A new part begins with a copy of the text and marks of the one it is made from.

- `PartID` is a type of its own, as ids of parts and prompts are easily mixed up; the first part of prompts from before has the id of its prompt, so a mix-up works there and nowhere else.
  The tests give parts other ids (`otherParts`). What is done with text or marks is `/parts/{id}/…`, what with the whole prompt `/prompts/{id}/…`.
- **The active part** is in the URL (`part`), never in the database, so that two tabs can work in two of them. Without it: that of the revision or image shown, else the one worked on
  last (`selected`). A request about a source names the part too, or is refused (`sourceIn`): a mark in the wrong part would not be noticed.
  An image of another part can be looked at without leaving the active one.
- "2·5" is part 2, rev5 (`RevLabel`), also "1·5" as soon as there are two. Parts are numbered by place, so a move or delete renumbers them: **store the id of a part, never its number**, in
  lineage too. Revisions start at 1 in each and keep their gaps.
- The starred results in the order of the parts are the finished thing; the first of them is the tile.
- **The history has three modes** (`parts` in the URL, `sel.Parts`), which stay when another part is opened. Small: the active part in full, the others are rows with a little picture of the star,
  empty without one; its button folds the active one too (`fold`), to go to another. There each has a handle to drag it to another place, which opens nothing. Stars: the starred one of each part and nothing else, so the finished thing: in the order of the parts, not the newest first
  (`forward`), for the keys, Select, the slideshow and the film (`filmDir`); going to one opens its part, so that text and picture fit. All: everything in full, where a click on an image leaves the active part.
  Except with the stars the slideshow, the film and "All" of Select stay in one part.
  The modes are first in the heading and Select is beside the size, so that neither jumps when the buttons between them change.
- The fields of the editor and beside Generate, and what the browser keeps for them, go by the id of the part (`editor-<id>`), else a text is saved into the wrong one. A link into another
  part loads the whole page for the same reason.
- A frame of a clip is chosen for each part; `sources.frame` is only the one chosen last, for thumbnails where no part is meant.

**Editing.** Generate with `mode: "edit"` and all pictures in use, in their order (`Sources.Pictures`): the first is `<Picture 1>` and gives the
size. The names are the same for all models, so that a text goes on working with another one. "Edit this one next" takes the marks from the others. Uploads are turned upright, into sRGB
(`pic/color.go`) and shrunk to 2048 pixels, the most a model makes. HEIC is read by the browser (only Safari
can), as Go has no decoder for it. Ask AI has its own instructions for edits (`edit.md`) and gets the image; a model
that cannot see is asked again without it.

**Lineage.** (`store/origins.go`, `lineagejson` of images and archive items) What a thing was made from, and
that in turn (`Origin`, and `With` for the others of an edit from several and for what a video ends with, `End`): ids, uuids, revision, seed, frame, the parts of a stitched video. **Whatever makes a copy, or a
new thing from an old one, takes the lineage along and adds to it**: files have no metadata, so it is the
only way from a bad part of a film back to its video and seed. It stays when the original is deleted.
**Never a name or a text in it**: they come from prompts, and who deletes one wants it gone. What is still
there is looked up when it is shown.

**Live updates.** One SSE stream per page (`/events`, `stream.js`); behind a proxy that holds an endless answer back, such as a
quick tunnel of Cloudflare, each answer is one with the next events and ends (`once`). Events are hints without content; `live.js` fires them
as `mig:<topic>` on `<body>` and regions refetch themselves. A change calls `settle()`, which also notices
changes made by another process.

**Access.** Password login, CSRF cookie and token, Origin and Fetch Metadata checks, a Host allow-list
(`web.hosts`), strict CSP. All routes but `/login` and `/static/` go through `private`; a test tries them all. Passwords are checked a second apart, right ones too. A password is required beyond loopback. Without one, only `localhost` and
loopback addresses are answered and proxied requests are refused. `--listen`, `--hosts`, `--api`,
`--api-key` and `--password` save to the stash, nothing is for one run only; without a value they ask in the
terminal, and an empty answer is the default, no key or no password.

**Sandbox.** The Agent Sandbox of mlx-serve is a Linux VM (Debian, arm64, root), a way to try Sloppator
without trusting it; known by `/.vz-init` (`sandbox.go`). A new config there gets the gateway as the address
of mlx-serve and listens on `0.0.0.0`, as only such ports come to the Mac. The VM is stopped with everything
still running, so `--web` checks the database first and does not start with a damaged one. "Reset Sandbox"
deletes the disk but not `/workspace`, so the default stash is there.

## Videos

(`gen/video.go`, `video.js`) Single clips of LTX. mlx-serve sends raw frames and raw sound, and `clip` makes
the file, without ffmpeg: H.264 Constrained Baseline with every frame whole (it can be cut at any, and they
are made in parallel), lossless FLAC (each frame names its rate, else QuickTime is silent). Patents on so old
a part of H.264 are gone or nearly; never H.265. The tests compare with ffmpeg where it is installed.

- There is one kind of video prompt; its source media decide what it does. The first picture in use is
  the start, the second the end, for models that do not follow them. Each video records in its request
  the ids it was made from, so changing the marks changes no history.
- mlx-serve cuts the image to the shape of the video, so the nearest shape is chosen (`VideoSizeLike`).
  Sizes are multiples of 64, and 768 MB of raw picture is the most it sends (`CheckVideo`).
- What the page needs as a picture of a video, the browser makes, as PNG
  (`seekFrame`, `frameOf`). "seeked" alone does not mean that the new frame is there.
- "Continue this video" puts it into the source media of the next prompt, or of the same, at a frame 5 before the end (`store.Overlap`): so there is something
  to compare when the two are stitched. With 10 the hands were too often still moving.
- ▶ in the history plays all videos from old to new as a film, each only to the frame from which the next one
  goes on (`watchCut`). So a history with the bad tries deleted is a film.
- Mode (`Preset.Mode`, `setMode`): 1-stage is the distilled model; "2-stage" makes it at half the size with the full one, then enlarges and
  refines it. Only the mode is offered, with the values of "Quality" and "Super Quality" of mlx-serve's app behind it.
- **To a sound** (`Sources.Sound`, `soundtrack`): the source used as a sound, also a video, is what LTX makes the video to: who is seen speaks or
  sings it, and it plays in the video as it is. The length follows the sound (`FitSecs`), one chosen longer is filled with silence. 1-stage cannot do it, so there it
  is made with 2-stage, and the page says so (`ModeWithSound`). A clip that is there twice can give the picture to begin with and the sound, each noted in the lineage.
- LoRAs work as for images, from the model preset and above Generate; steps, guidance and negative prompt are not offered.
- MiniMax-H3 is supported from reading the source of mlx-serve, never tried: its license forbids the use in the EU, UK, USA and
  South Korea. So it is never chosen by itself (`setup.go`), only with "+ Use". Its lengths are 17n+5 frames, its sound 32 kHz.
  REF2VA and FastH3 have no first and last picture, but follow all source media in use (`TakesPictures`): in the corner of
  each is its name in the text, `<Picture n>` (`Preset.Detail`: how big the model sees them). n is its place among the pictures in use, as the model counts without gaps; the text is never changed for it.
  Whole videos are `<Video n>`, counted on their own (`gen/follow.go`). They are sent as single pictures, 24 in a second,
  from the beginning and no longer than the new video. The decoder for that (`clip/decode.go`) reads only what our encoder writes: no videos from elsewhere.
  Their sound is never sent along: mlx-serve would number it as `<Audio n>`, and these are for sources used as audio, else the numbers jump.
  One made so does not go on from them (`Origin.As`).
- Not yet, hidden and refused: Ask AI, making it again, an edit from it, the settings of the next ones.

## Sounds

(`gen/sound.go`, `sound.js`) Each kind has a prompt of its own, as the text is another thing for each: what is heard, the style of a song,
the words to speak. So each has its own model presets and default, a button only where there is a model for it, and nothing to switch between. What they make is the
same afterwards: a FLAC without metadata, of 16 bits (ACE-Music sends 24), with a picture of the waveform, so that tiles, slop pit, archives and Undo work
as for images. The picture is square, as tiles are, and stretched on the stage and in the history, where the tiles of sounds are low.

- What a model takes (`gen.Limits`, by family) was read in the source of mlx-serve: the lengths, whether they are only the most, its steps, whether it only sings.
- **A song is one text**, in the one field, with one Ask AI and one diff: the style, then the lyrics, which begin with the first line that starts
  with a `[`, such as `[verse]` (`SplitSong`; `syncSong` in `editor.js` counts by the same rule beside Generate). It is cut in two only when it is sent, and only
  the empty lines between the two are left out. Without such a line the request says "instrumental".
  ACE sings all as English unless told the language (`Preset.Language`, and above Generate); the others find it out.
- Sound effects take a second to make, so 4 is the number to begin with; songs take longer. The tile of the prompt is a cassette.
- One chosen by hand or with the keys plays at once, as there is nothing to see, and a click on the one shown stops it or goes on. One that comes to the stage by itself never plays.
- **Speech** (`gen/speech.go`): the text is only what is said. The voice stands where the size of an image does: one of the model (`Voices`: Kokoro has 54, Ming 3),
  or **copied** from what is marked "Use" in the source media, one at a time: a recording, another sound, or a video for its sound. Sent are its first 20 seconds, as mono of
  24 kHz (`clip.Mono`), the least all models take. Kokoro cannot copy, so there Generate refuses the mark; Qwen3-TTS has no voices of its own to choose, and makes up one without a mark.
  The models tell the language from the text; the voices of Kokoro are each for one.
- A voice comes only from what was made in Sloppator: no files from outside, so nobody's voice is taken by accident.
- Sound effects are made from the text alone: no source media. A **cover** (`gen/cover.go`, only ACE-Step, `Limits.Covers`) is a song with an old one marked "Use" there
  (`Prompt.Listens`): the same band and much of the tune with the style and lyrics of the text, exactly as long as the old one. It is sent as mono of 24 kHz and 4 minutes at most, as
  proxies such as mpd-llm refuse more. Only songs made in Sloppator, as with voices. Among those of a video a sound is `<Audio n>` for the models that follow all kinds, and for LTX what the video is made to, see Videos.
- **Radio** (`radio.go`, `radio.js`, `radio.css`, `store/radio.go`): a window of its own with none of the other scripts but `stream.js`, so that it plays on whatever happens in the
  page, and its stream stays open while it is hidden. New songs first, the oldest first, old ones at random while there are none; played to the end is heard.
  A station is a folder with all inside.
  A song sent there with the icon beside it is followed by the later ones of its prompt (`follow`). "Sell the song to another group!" makes the very song that plays once more, by another music model picked at random (`otherGroup`; never MiniMax by itself), and never as a cover, so that others sing, in the background lane; it belongs to its revision, however old. It never makes any unasked.
  "Listen to their new album!" (`webui/album.go`, `ai/album.go`) makes a new prompt after the one that plays, with a copy of the song in the source media, and has the chat model write 8 revisions, each
  sung as a cover that follows the old song with 5 to 7 of the 8 steps of ACE-Step (`albumCovers`): with 4 the singer becomes somebody else; with the first one there the radio goes over to it at once, as it does to a song that was sold (`arrived`). The chat model gets the style, a subject
  a mood and an instrument in front, all picked at random (left alone it writes about mirrors each time, in the sound of the old song) and the parts with their number of lines and words, but **never a line of the old lyrics**: even one shown only
  for its language came back in every song. Only `setup.MusicModel` makes albums, as it was tried and older copies of the 4-bit one cannot; the button says so.
  The page and the radio stop each other through a `BroadcastChannel`. What is sent to the radio starts within the click
  in the page, before its list is asked for (`playSent`): later Safari refuses to play it. A window nobody has clicked in may not
  play at all, so then it takes over a player started by the page (`handRadio`, `takePlayer`): that one may. A skin is a block of variables in `radio.css` and a line in the
  list of `radio.html`; none has the green of fresh drips. The bars of "Amp 98" are only for show: real ones would take the sound through Web Audio, which browsers stop.
- Not yet, hidden and refused: Ask AI for sounds and speech, chats about those, making it again, stitching and cutting. Of the models: tempo and key, how closely a cover made by hand follows, the score of YuE2.

## Archives

A prompt is for making, an archive for finishing, and a safety copy (`store/archive.go`). It owns copies, in
`archives/<archive id>/`, so that one archive can be taken from the stash without Sloppator. A file never
moves: another archive gets a copy of its own. Its page works as that of a prompt, with the same ids and
classes (`inArchive()` in the scripts; an item is `a<id>` in `data-image`), but in the user's own order, and
forward. Names of items are only labels. Uploads are images only: a video would need its metadata removed
and a format browsers play.

**Tools** are icons beside the item, as they begin with it. Each makes a new item and leaves the old ones as
they are; frames are copied, so nothing is lost however often the result is used again.

- **Stitch** (`stitch.go`, `stitch.js`, `clip.Join`): this video and one more of the same size. "Merge" is
  for one that goes on from the other: the browser looks for the two frames that fit best (`matchJoint`),
  "Ghost view" shows both by half. "Cut" puts one after the other, also with a transition: `transitions.js`
  draws its frames, only these are encoded (`clip.Transition`). A new kind is a function there and its name
  in `stitch.go`. The result is played by two players on top of each other; more at a time is choppy.
- **Split** (`split.go`, `split.js`, `clip.Cut`): cut at frames, leave pieces out, make one video or one of
  each piece. It trims too.

## Chats

(`store/chats.go`, `webui/chats.go`, "Help" in the folder column: the chats do the helping.) A question is
stored at once and queued in the chat lane; the answer is stored only when it is complete. Sent are the chat
instructions (`chat.md`, with the few facts about mlx-serve and Sloppator that models got wrong: keep these
true), the text of the mate, a line made by Sloppator (`ai.About`: the model, and whether the talk leaves
this computer), then the whole conversation. Answers show as a small subset of Markdown (`markdown.go`),
escaped, links as text.

- **Mate** (`ai/mates.go`): who answers, how he talks and what he is good at. The **regulars** are built in
  (`instructions/regulars/`) and known by short ids; nobody replaces them, so that a release can improve
  them. The user's own are `mates/<uuid>.md` in the stash. A file is `# Name`, `> the line of the card`, an
  empty line, the text; the model gets only the text. A chat keeps the id (`chats.personality`; old ones a
  name); for a mate who is gone the bloke answers.
- A mate of the user without any text is the **raw** model (`Mate.Raw`): only the conversation is sent, to see what the model does
  by itself. Such an answer has "(raw)" behind its model, stored with it, as the mate can change.
- A new chat begins with the cards. Their order never changes, a new regular goes before the Support guy, who is the last (`regularIDs`).
  The mate is fixed then, as the model would copy how the one before talked. The cards do not tell where
  they are from: people are to find out.
- The list is by the newest message, pinned ones first, by the same order.
- One job each. The **Support guy** has the only user documentation there is: keep it true when a button,
  page or key changes, and short, as small models get lost in long texts. Any mate with "support" in his
  name is also told what is installed (`installed.go`). The **Video guy** knows the art of LTX, but hardly any
  button, the **Composer guy** (whoever has "composer" in his name) the art of songs. They send people to each other. Jokes and slang are only for chats: elsewhere they would end up
  in pictures.
- "Ask for help" beside a text and "Let's discuss this" under an answer of Ask AI open the cards with that
  prompt above them (`about` in the URL, `talkAbout`) and one marked "Best for this". The first message is
  then made here (`opening`), not by the model.
- "New prompt from this" (`openNewFrom`) is under every code block of an answer, whatever its label. It opens
  with Image, also for the text of a video, as that is mostly rubbish without an image to begin with. Video offers the
  images made from this chat to begin with, "Continue video" its videos to go on from. A block labelled `song`, or with a `[verse]` in it, opens with Music,
  and its length follows the number of lines (`SongSeconds`). The chat shows what
  was made from each block (`chat_prompts`), and folds the text of such a block at once; a click opens it. Only quick actions there, no settings.
- The chat model is the one of Settings, for all, and can change in the middle of a chat; each answer keeps
  who wrote it. Asked for a model it does not have, mlx-serve says nothing and answers with whichever is
  loaded, so `chatModelThere` looks at its list before every question. When the model was deleted, or the
  chat got too long for it (`mlx.ErrTooLong`), the chat offers others to go on with.

## Web UI

Columns: folders, prompts, the prompt itself, history. Selecting replaces only what is to the right, and the
selection is in the URL. Queue, Flagged, Settings, Help and Search are pages beside the folders. English
only, desktop browser first.

- Function first: no big dialogs, but panels, one at a time, closed by Esc, × or a click on an image. Over
  everything but the history: the page of a revision, "Show changes", making an image again. Over the right
  half (`#side`, `panels.js`): what is done with things that should stay in view, with chips and rows to
  click. What needs the picture in view stays in the middle. Dialogs are for deleting and short questions.
- Folders and prompts are never hidden, only narrow (`.nofold`, `.nomid`): words go (`.lbl`), icons stay where they were.
  So every row there needs an icon of its own. Only the tree of folders has none, and is gone then.
- "Manage folders" opens the tree as a page (`tree` in the URL, `treepage`), with the items of each; folders are added only
  there. It is the tree of the column in another place, never both.
- A click on a folder opens all of it as a page of tiles (`all` in the URL, `folderpage`), to find things and drag them
  into order or into other folders, and so does its name over its prompts. A click on
  an item goes inside it, and so ends it; the name over the tiles goes back to the column. What can be added (`addfoot`) is under both: rows in the column, cards with a line about each here.
- A tile tells by its shape what it is, also when it is small: a video has the sides of a film strip, a collection is a
  pile, an archive a box with a lid, sounds are a cassette. A new kind gets a shape of its own. What the next result is made from is on it too (`usedSources`): little
  pictures, on small tiles only gray squares.
- The headings of all columns and pages are equally high (`--head`), so that nothing jumps from one to the next.
- A heading opens its thing, icons beside it act on it. Rare actions are in ⋮ menus: a `<template>` inside the
  button, shown in the shared `#menu` popover, so that a refresh of the column does not close it.
- Buttons say what they do ("Delete prompt") and hide when they have nothing to do. Beside the text they are
  words in one column (`.actcol`), beside the picture big icons (`templates/icons.html`, one line width,
  filled where a state is on).
- Nothing moves under the pointer: what opens at the bottom opens upward. A button that is there only in some modes
  leaves its place empty, and the history keeps room for its scrollbar.
- A name is edited in place only where a click on it cannot be meant to select the thing. Where it can, as in the headings
  of parts, "Rename…" is in the ⋮ menu.
- Deleting images and archive items has Undo in a notice (`#toast`), and deletes while it shows join it. What
  has no Undo (a folder, prompt, archive, chat) asks first, in a dialog.
- Panels and lists that ask for a folder begin with those visited last. The first choice has the focus, so
  that Enter is enough.
- Sizes, folding and other habits are kept per browser (`mig.…` in `localStorage`). Every slider for tiles is
  the same control (`.tilesize`, `tiles.js`), with one stop for each number of columns.
- Arrows: in a column that was clicked they go through it, else ← and → go to newer and older images, ↑ and ↓
  to other revisions. An item opens when the keys rest on it, so that fresh drips passed by stay fresh. F
  flags and J goes to the next fresh drip: the keys with the markers, to be found without looking. Keep them.
- A click on the image shown makes it big, for going through lots of images without moving the mouse. Zoom and
  place stay with the next image, to compare the same detail.
- J and the slop pit go on from the image chosen last, so that none is passed over. A run of jumps is one step
  for the browser's Back.
- Select: picks are numbered in the order of the clicks, which is the order a collection, an archive or
  a video or image prompt gets them in (`startvideo.go`; videos are left out for a video; an image, from an archive only, takes them
  too, all in use; of several images for an FLV model only the first is, as a second would be the end). On the page of a
  folder (`folderpage.js`, `store/items.go`) they have a tick only, as what is moved keeps its order.
- Images in the slideshow are numbered by age, so that a number stays when new ones come. History is newest
  first, collections and archives read forward.
- Changes always read from old to new, whitespace always marked: there is no mode to hide a changed line break.
- Search (`store/search.go`): every term is quoted, so nothing typed is FTS5 syntax. The field is outside the
  refreshed region, as it is typed into while the page is replaced.
- "Add…" of the source media says in red that real people must have given their permission, alone for 4 seconds, so that
  people stop to think: keep it.
- A new stash has the folder "Experiments" with one prompt (`store/example.go`), so that the first click can
  be Generate. Deleted, it stays deleted.
- While the queue works, sloppator advertises itself above it (`static/slogans.txt`). Silly is right there,
  and not where people work. Secrets (`secrets` in `keys.js`) are for people to find; they only say
  something and never do anything.
- Glowing green (`#7dff1f`) means a fresh drip and nothing else; the one exception is the + of "Add image
  prompt". Used for more, it would stop catching the eye.
- Colours are the tokens at the top of `app.css`: what the user asks the AI on blue (`--ai`), what the AI says
  on slop green (`--slop`), nearly neutral around images. Text contrast at least 4.5:1 in light and dark.
- No spelling or grammar checks anywhere, and `fields.js` marks every field against extensions, as they send
  the text away.

Traps:

- Setting `textContent` puts a new text node, also with the same words. In a button, under a press, the click can be
  lost (seen in Safari, about 1 in 20 of Generate). What runs after every swap writes only what differs.
- The editor is a plain `<textarea>`, and its undo stack must survive. It is `hx-preserve`d and never inside a
  refreshed region. New text goes in with `execCommand('insertText')` (`mig:settext`), never `.value`, and only
  while the field is visible.
- Templates write `<textarea>` plus a newline before the text: the HTML parser drops the first newline.
- A region is replaced at any moment. State that must survive goes on `<html>`, in a CSS variable or in a
  script, and is put back after the swap. No button in a region that an autosave swaps: it can vanish under a
  click.
- Browsers read response headers as Latin-1: text in `HX-Trigger` goes through `headerJSON`.
- New `<img>` elements are blank until decoded, which flickers. `live.js` puts the old elements back after a
  swap and holds the old stage picture.
- Safari has no scroll anchoring, and may give a picture that is not loaded yet no height, `aspect-ratio` or not: the box
  around it has the size, and a place scrolled to is held (`holdCols`). Chrome hides such faults.
- What is typed while a request runs is lost if its answer replaces the field: turn the fields off
  (`hx-disabled-elt`) where that can take seconds.
- An instant answer can beat the region that waits for it (see `load delay` in `ai.html`).
- In browser tests, wait until htmx has bound the swapped content; a click right after it appears is lost.

## Learned about the models

Tested in December 2026. Qwen-Image 2.1 Turbo:

- A seed repeats an image only with everything else equal; another size or guidance gives an unrelated picture.
- One added line break keeps the layout but changes details. Markup is not drawn into the image.
- The negative prompt does nothing without guidance, and so nothing in turbo models, and little with it.
- LoRA strengths: ±0.1 changes a smile, ±0.4 the person, the composition holds. Their order hardly matters.
- Edits (also FLUX.2 klein; Krea cannot): what is not asked for stays practically the same. Removing one of
  several like things takes saying exactly which, and a few seeds. mlx-serve refuses a mask.
- Edits from several images (`ref_images`; Qwen-Image takes 10 in all, FLUX.2 4): Qwen follows `<Picture 2>` in the text, in any order, and
  "image 2" just the same, seed for seed. FLUX.2 klein mixes two hats when told only the number, but takes the right one when told how it looks.
  An image that the text does not need leaks into the result: a hat on a hat. Some seeds leave out the new place. Best: only the
  images needed, and say both, "the green hat from <Picture 2>".

LTX 2.5:

- It does what the text tells, in that order, sounds too. First the picture, then what happens, then camera and
  sound. Text alone is a lottery; the image it begins with is what makes it good.
  With one, the text leaves out all that it shows (looks, clothes, place, light) and tells only what happens: so do the Video guy and `opening`.
- A person: an image already in motion, not posing, then small, slow moves. Fast ones give four hands and
  flipping faces. A hidden face (a helmet) and water are easy; there one plain sentence with what happens and
  why ("The rider is tired, so he drops the bike into water and walks away cursing") did best.
- Told what only a wheel does, the bike stays in place; told that the wheel is not spinning, it spins more.
- Speech: words typed in quotes, with how the voice is, come out with perfect lips, but in another voice each time. Made to a recording, the same words
  in quotes must be in the text too: with them lips and gestures fit nearly perfectly, without them it is dubbing, from passable to very bad.
- A clip that begins with the last frame of another: that frame comes twice, the joint is smooth in the
  picture, the sound begins anew.
- An end image is reached early, then all stands still. Two pictures of one shot are acted out, quite different
  ones only faded over, whatever the text says. So make the end image as an edit of the first one.
- The sound is 16 kHz stereo and a thirtieth of a second shorter than the picture: fill it up before joining.
  Previews are 22 pixels wide, the "total" of the progress is wrong while the prompt is read.

Instructions for small chat models:

- What is left out counts more than what is put in: told one thing in one file and the opposite in the next,
  they still do the first.
- Several characters with one job each do better than one that is told everything.
- An example of the answer works where a rule does not, and what is said last wins.
- A big job is many small questions with code between them, as the albums are: code picks what differs (left alone, a model has the same idea every
  time), counts, checks each answer, asks again when it is wrong and remembers what is done. Each result goes where a person can see, change or delete it.
- What must not come back in the answer is not shown at all, not even one line as an example of something else.

## Parts: what is left

Built: parts with their tables, see How it works. Still to come, when the user says so: **the reorder mode** of the source media. Reordering the
pool gets a mode of its own, which warns, naming the parts, only where the numbers of used pictures change.

Ideas, not agreed: join prompts as parts, move a part to a prompt of its own, parts for speech and music.

## Plan

1. Fresh starts, before it is shown to anybody: a new user with only the README, from the download to the first
   image, several times; what makes them stop and think gets fixed. Videos in Safari.
2. The settings of the next images as a draft in the database instead of the browser.
3. Sounds from files as source media, which need the same warning about permission as "Add…" of images, more so for a voice. Making a finished edit bigger.
4. Archives: moving many items at once, trimming images.
5. Video: a storyboard, what is still refused there.
6. The reorder mode of parts, see above; parts may be the storyboard.

Maybe later: mixing sounds in archives, a tool beside Stitch: speech, music and effects on top of each other, how loud each is and when it begins, also under
a video; captions in collections, two pages of them at once, dragging images onto a collection; filter and
compare as modes of the history. "Ask for help" at a failed job, with the Support guy marked.

Experts: mates that know one thing, such as painting or manga, set on a folder and inherited like its model
preset, to be the one marked "Best for this" there.

Chats with hands, done safely: the model only proposes, with markers in its answer, which Sloppator shows as chips
in the sentence; Sloppator acts, and only after a click. First looking (search the prompts, chips that open them),
then changing (make a folder, move, rename, flag, add to a collection), with a preview before and Undo after.
Markers are easier for a small model than tool calls: test that first.

- A short, fixed list of actions, each checked. A broken or unknown marker stays plain text.
- Never deleting. Flagging is the most it can do; the user deletes.
- Sloppator writes the chip and the preview, from the action itself, never the model: it could say one thing and
  do another.
- Only markers in the model's answers count, not in questions or pasted text.
- Off until switched on for a chat, so that a mate from a stranger cannot begin to ask for things.
- No shell, no files, no internet, whatever is asked.
