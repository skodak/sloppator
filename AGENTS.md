# Sloppator: notes for agents (and the odd human)

Single-user web UI for making images with
[mlx-serve](https://github.com/ddalcu/mlx-serve): write prompts, keep every revision,
generate many seeds cheaply, keep the good ones, rerun the weak ones later.
Go, SQLite, htmx, some plain JavaScript. This file holds the rules, the design and
the plan; keep it true when you change something it describes.

## Rules

- **Never lose the user's data.** A stash (below) is never wiped. A change of
  `schema.sql` needs a step in `go/internal/store/upgrade.go`; a released step
  is never edited. The versions began again at 1 on 2026-12-23, with a mark in the database (`appID`): one from before, without it, is refused and left as it is.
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
macOS, makes the tag (the date, unless a version is typed), builds and publishes with checksums and a signed note of the commit.
Never upload files built elsewhere.

A new or updated Go module, or htmx: update `NOTICE` with its license. mlx-serve (MIT) is in it for pieces taken from its source. `LICENSE` and `NOTICE`
are copied to `go/internal/webui/static/*.txt`, so that a program passed around alone has them
(Settings, About); a test compares them.

## Code

    go/cmd/sloppator/    the command: --web, the settings --password, --listen, --hosts, --api and --api-key (password.go asks for them), the sandbox of mlx-serve (sandbox.go), --stash, --doctor (checks in store/doctor.go, read-only), --backup (store/backup.go)
    go/internal/config/  config.json: reading, and changing it from Settings (edit.go)
    go/internal/safefile/  writes a file whole or not at all, also when the machine stops: use it for all the user would miss
    go/internal/setup/   the first models of a new stash
    go/internal/store/   SQLite, image and archive files, jobs, upgrades; all the SQL is here
    go/internal/pic/     image files the user brings: limits, upright photos
    go/internal/clip/    video files: H.264, FLAC and MP4 from raw frames and sound; reads its own back and joins them (join.go)
    go/internal/mlx/     HTTP client of mlx-serve (images, videos, chat)
    go/internal/gen/     one image: preset + prompt to request, redraw, regenerate; one video (video.go)
    go/internal/ai/      chat tasks and their instruction files
    go/internal/webui/   server, auth, events, queue runner, handlers, templates, static

In `webui`, a topic has the same name in Go, `templates/` and `static/js/` where it has all three. `http.go` has the small helpers of
the handlers, `undo.go` the Undo of deletes (one list for each kind of thing). The scripts are plain files that share their functions,
loaded in the order of `head.html`: what runs while they load may use only files before it (`live.js`). A new script goes there too.
What Esc closes, and in which order, is one list, `closable` in `keys.js`: a new panel gets a line there, not a handler of its own.

`mig:` events and `mig.` localStorage keys come from the old name (migwebui) and stay.

## Words

- **Stash**: one folder with everything: `config.json`, `password`,
  `instructions/`, `mates/`, `database.sqlite`, `prompts/`, `archives/`. Default `~/.sloppator`, another
  with `--stash=DIR` on any command (and see Sandbox). Stashes are independent; cookies are named
  after the port and a mark from the password hash, so that logins do not replace
  each other and the name tells nothing about the stash.
- **Folder**: nested to any depth, ordered by hand. Its only inherited setting
  is the model preset (nearest set one wins). Names are any text
  without `/`, 64 characters at most, unique among siblings (ignoring the case of a-z). Users name the levels; the app gives them no meaning.
- **Prompt**: an item in a folder, shown as its image. Has revisions, images, a
  draft and optionally its own model preset. Addressed by id; the
  title is only for show.
- **Edit**: a prompt whose text says what to change in an image (`kind` `edit`, set when
  it is made, never changed). It begins with its **start image**, a copy of a file or of an
  image of the stash, attached to revision 0, which has no text: everywhere that number
  means "no text yet". Both go only with the prompt. `base_drip_id` is the image the
  next edits start from, NULL the start image.
- **Revision** ("rev7"; "version" is only for the program and the database): immutable text with a source (`edit`, `ai`, `describe`,
  `copy`; the history says "edited", "by AI" and so on, as `edit` would pass
  for an edit of an image) and a note. Made by "Save changes", by Generate when
  the text differs and by Accept. An old one is
  generated with the selector beside Generate, or copied with "Copy to clipboard". Typing only autosaves the draft.
- **Image**: belongs to one prompt and the revision it was made from. Named by a
  UUIDv7: `prompts/<prompt id>/<uuid>.png` and `.thumb.jpg`; the folder goes with the prompt, and no id is given twice. Nothing is written into
  the PNG; the uuid is the link back. One star per prompt picks its tile.
- **Video prompt**: a prompt with `media` `video`, set when it is made, never changed; everything made from it is a video, a row of `drips` like
  an image (`Image` in Go, `Video()` tells). Its file is `<uuid>.mp4`, and beside it `<uuid>.png`, the first frame, is its still: `/img/<uuid>` and
  the thumbnail show that wherever a picture is shown, `/vid/<uuid>` is the video. Whatever moves or deletes a file takes all of them (`allFiles`). It can have any number of **start images**, copies attached to revision 0 as that of an edit, which stay when the
  originals go; a video prompt can do without, so here they can be deleted. See Videos.
- **Drip**: slang of our own for anything a model made, an image or a video. A **fresh drip** is one nobody has
  looked at yet, a **flagged drip** one with a flag (below). For talk, slogans, and the tooltip and notices of the slop pit;
  buttons, menus, Settings and the Go code say "image", as they must be clear at once. In the database it is the plain name of what is made,
  of any `media`: the table `drips`, with `drip_id` in what points to it.
- **Slop drip**: the shape of the slop in the corner of a drip, its own for each (`slopdrip.go`): green at the top left of a fresh one,
  dark at the top right of a flagged one, an outline there while one is pointed at.
- **Splash**: thrown slop, one shape for all (`splash` in `icons.html`): with the number of fresh drips at the top left of a prompt's tile
  and, small, on the folders, and with a + on "Add image prompt".
- **Slop pit**: the row under the history where the fresh drips of all prompts collect; see Web UI.
- **Flag**: an image picked into one list of the whole stash (`flags`, with its own order,
  `store/flags.go`), from the flag in a thumbnail's top right corner or F.
  It is the image's slop drip mirrored: an outline while the image is pointed at, filled and dark when flagged. Flagging marks the image as seen, so it never has both. The Flagged page
  (`?flagged`, `webui/flags.go`) shows them as numbered tiles to drag into order, and acts on
  all at once: add to a collection (in that order), "Clear all flags" (Undo; the images stay), or "Regenerate…"
  with another model preset (in the side panel, with the tiles still in view; the preset and "Clear their flags", on by default, are
  remembered per browser): `gen.Regenerate` with `preset_name`, the image's text, seed, size and
  LoRAs, the model's model, steps, guidance and negative prompt, all in their order at the
  end of the background lane, to run overnight; unwanted ones are taken out of the queue. Edits are left out of that, as their text does not describe the picture.
  Deleting an image takes its flag (Undo puts it back in its place). Meant to grow: more
  actions on the flagged ones go there.
- **Collection**: images of any prompts in reading order, to tell a story. An item
  of a folder like a prompt; the two share one row of positions (`folderItems`,
  `moveItem` in `store/collections.go`). It only links: deleting it keeps the
  images, deleting an image takes it out (Undo puts it back, and the dialogs warn).
  An image is in one at most once. ★ picks the front page, the picture of its tile;
  else it is the first image.
- **Archive**: items of its own (photos and videos), a safety copy against deleting
  something by accident. An item of a folder like a collection (`store/archive.go`,
  `webui/archive.go`), but it owns copies: an upload (cleaned and shrunk like an edit's
  start) or "Copy to archive…" (beside the picture, and for the images selected in the
  history) makes a new file under a new uuid, in `archives/<archive id>/`, so that one
  archive can be taken from the stash without Sloppator. A file never moves: another
  archive gets a copy of its own. An item is a set of files with one uuid, a video with its still and thumbnail, so they never collide and it is known what belongs together
  (`allFiles`). Videos come only as copies, no uploads yet: those would need their metadata removed and a format browsers play. Its page looks and works as that of a prompt, with the same ids and classes
  (`arcstage`, `arcstrip`, `item` in the URL, `inArchive()` in the scripts; an item is `a<id>` in `data-image`): the stage, and at the right the items as in the history, but in the user's own order, dragged, the first at the top left; the keys
  and ▶ go forward, as in any player, and stop at the last one unless Repeat is on. "i" tells its lineage, and the line under the picture leads to the original. "Upload images…" is in the ⋮ menu, as it is not what archives are for in the first place; files can be dropped anywhere. Deleting a prompt keeps them; deleting an item asks (it is
  the safety copy) and has Undo, joined as image deletes are, deleting the archive or its folder asks and takes the files.
  An item has a name, only a label, to organise them: the uploaded file's name, or for a copy
  of an image its prompt and revision ("Hero rev3", `Store.ImageLabel`, fixed when copied);
  a field under the picture (Enter saves, Esc does not, Tab saves and goes on to the next), and search finds it.
  The brush beside it makes a new edit of it, in a folder chosen first. ★ picks the picture of its tile, else it is the first item. The tile counts "items",
  as sounds and more come later. No duplicate check yet.
  A prompt is for making, an archive for finishing: it has **tools** (icons beside the picture, as they begin with the item shown), and each makes a new item, a plain file, and leaves the
  old ones as they are; how it was made is in its lineage. The first is "Stitch" (`stitch.go`, `stitch.js`, `clip.Join`; there when the archive has another video): the video shown comes first, a click on the one that follows opens a panel: at the top the last
  picture of one and the first of the other, a slider under each, and under a divider (`mig.jsplit`) the result with a slider of its own, played by two players on top of each other (`resultOf`), as the file is made only at the end.
  It has two modes: "Cut" puts one after the other, "Merge" is for a video that goes on from the other, with "Find the best match" and "Ghost view"; it opens in Merge when two frames look alike, else in Cut with both whole. Only Cut has transitions (none, fade over, black, white, wipe, slime; ½, 1 or 2 s): `transitions.js` draws each frame for the slider, once ahead for playing (three things at a time would be choppy), and in full size for the file. The browser
  sends them as PNG with "Stitch", as there is no decoder here, and only these are encoded (`clip.Transition`). A new kind: a function there and its name in `stitch.go`.
  "Ghost view" shows both by half where they overlap, to compare while it stands still (off while it plays: two videos at once were choppy); the file has a plain cut and the name typed above "Stitch". The browser looks for the two frames that go together best, by their pictures and movement (`matchJoint`).
  The frames are copied, so nothing is lost however often the result is stitched again; the picture is cut, only the sound blends (120 ms). Both must have the same size. Planned: trimming images, music.
  The second tool is the scissors beside a video, "Split this video" (`split.go`, `split.js`, `clip.Cut`): "Cut here" at a frame, a click on a piece leaves it out, and what stays becomes one new video, or one of each piece
  with a number after the one name (names are changed faster in the archive, with Tab). So it trims too: two cuts, and the ends out. Frames are copied; the browser sends the first picture of each new video, as its still.
- **Lineage** (`store/origins.go`, `lineagejson` of images, videos and archive items): what a thing was made from, and that in turn: ids, uuids (the names of the files), revision, seed, frame,
  of a stitched video its parts. **Whatever makes a copy, or a new thing from an old one, takes the lineage along and adds to it**: files have no metadata, so it is the only way back. It is for finding what
  went wrong: from a bad part of a film to the video and its seed, to run it again. It stays when the original or its prompt is deleted. **Never a name or a text in it**: they come from prompts, and who deletes one wants it gone. The links to what is still there are
  looked up; the details show both ways, also "Copied to", "Continued in" and "Stitched into".
- **Chat**: a conversation with the chat model about anything, not tied to images
  (`store/chats.go`, `webui/chats.go`): "Help" under Settings opens a page beside the
  folders (`?chats`, `?chat=ID`), the list on the left; it opens the chat used last in this browser tab, if any. A question is stored at once and
  queued in the chat lane as `{"task":"chat","chat_id"}` (no text in the job); the answer
  shows as it is written (`#chatwait`, a region of its own; the view follows it unless scrolled up), with a spinner, counting
  seconds and Stop below, and is stored as the next message only when it is complete: stopped, it is gone. Any code block of an answer can be a prompt, whatever its label:
  "New prompt from this" under it (`mdCode`, `openNewFrom`) opens a panel over the right half of the window: the text, the
  four folders visited last (`mig.visited`, per browser) and then all of them as rows, the model presets as chips; no dropdown (the user finds those fiddly) and no
  settings but the shape (square, landscape, portrait) as chips and a dropdown with the sizes of that shape (kept per browser), only quick actions. With model presets for both kinds, two chips at the top say
  Image or Video, and the rest follows, for a video also its length. It always opens with Image, also for a text for a video: a video from
  text alone is mostly rubbish, the text makes a usable start image. Video then offers the images made
  from this chat to begin with (`/col/chatstarts`): the newest prompt first, its starred one first, and the first is chosen already, with the nearest shape; a click on it again is for text alone. Once the chat has videos,
  a third choice "Continue video" goes on from one: the same frame and slider as "Continue this video" (`framebox`, `frameOf`), in the size and folder of that video. The folder
  visited last and its model preset are chosen already. "Generate now" makes the prompt and one image or video and stays in the chat; "Open prompt" goes there, to change things first. The text can be changed in the panel (kept for its block until the page is loaded anew; the chat stays as it was) and is exactly the prompt's first revision.
  The block then shows the prompts made from it (`chat_prompts`, `madeprompts`), each with its tile picture (starred, else newest), folder and state, kept up to date;
  a click on the picture shows it big, on the text opens the prompt. Deleting either side only takes the link. The instructions
  ask for image prompts in such blocks. "What does a horse look like?" is answered with one (`show.md`), but not by who has "support" in the name: he is there to support, and does not get that file. Nor does who has "video" in the name; all others get `video.md`, which sends
  people to "Video guy" for video prompts, as models guess wrong about LTX. Sent: the chat instructions (`chat.md`,
  with the few facts about mlx-serve and Sloppator it got wrong without them: keep these true), the text of the **mate** who answers,
  a line Sloppator adds after them, also after the user's own (`ai.About`: the model, "served by
  mlx-serve" when its `owned_by` says so, and where it runs as its address tells, `mlx.Place`:
  this computer, the local network or the internet, and so whether the talk leaves it),
  then the whole conversation. Answers show as Markdown (`webui/markdown.go`, a small
  subset, escaped, links as text). A failure or Stop shows with "Try again".
  The chat model is a dropdown at the top right (`chatllm`), the one of Settings, for Ask AI too; it can change in the middle of a chat, and each answer has the name of the model that wrote it (`chat_messages.model`). Asked for a model it does not have, mlx-serve says nothing and answers with whichever is loaded
  (2026-12-24), so `chatModelThere` looks at its list before every question, also of Ask AI. When the model was deleted, or the chat got too long for it (`mlx.ErrTooLong`), the chat offers the other models, in the second case only those with more room (`context_length`), and a click goes on from there. "Delete chat" (top right) asks,
  no Undo. Found by search.
  A **mate** (`ai/mates.go`) is somebody to talk to: how the model talks and what it is good at. The **regulars** are built in (`instructions/regulars/`), known by short ids (`bloke`, `racer`, `bro`, `support`, `video`; `regularIDs` is the order
  of their cards, a new one goes to the end), and nobody replaces them, so that a release can improve them. The user's own are files `mates/<uuid>.md` in the stash, added, changed and deleted (Undo) under "My mates" beside the cards (`mates.go`), "Start from" copies the text of
  another, not that of the Support guy. All files look the same: `# Name`, `> the line of the card`, an empty line, the text; the model gets only the text. A chat keeps the id (`chats.personality`; a name in those from before the ids), so renaming is nothing, and for one who is gone the bloke answers.
  He is chosen from the cards a new chat begins with (`chatcards`), and then fixed: the model would copy how the one before talked, and "You picked him, now he's your mate." "Good bloke" is
  there in the first chat; the list does not tell where he is from, people are to find out. "Support guy" has a guide to Sloppator in his file, the only
  user documentation there is: keep it true when a button, page or key changes, and short, as small models get lost in long texts.
  "Video guy", an eccentric from Wellington, writes prompts for LTX; the rules for them and one good example are in his file. He always gives two, the start image and then the video, which
  describes the picture again and so also works alone, for who feels lucky. When the example had only the video, he offered no image: the example counts more than the rule.
  He also knows how to plan shots, where to cut and how to write the clip that goes on from another (from its prompt, as chats have no pictures), but no buttons except "New prompt from this" with its "Continue video": he understands the art, for what to click he sends people to the Support guy, who sends questions of art to him.
  The cards never change their order, that would confuse. A chat about a prompt ("Let's discuss this",
  "Ask for help" beside the text of any prompt but an edit: `about` in the URL, `talkAbout`) shows the prompt's text, the question and the answer above the cards and marks one "Best for this": the Video guy for a video, else the good bloke. The click then makes the chat with
  a first message that is made here (`opening`); without a prompt nothing is stored before the first question.
  Any mate with "support" in his name, also the user's own, is told what is installed (`installed.go`), asked anew for each answer: model presets with their
  LoRAs and notes, the other models of the server, its LoRAs with what they fit and their trigger words. It stands after his text, before the line about the model. The others send users with such questions to him; so the entry
  in the folder column is "Help", while what is in it is a chat: the others give general help, he technical support. They are only for chats: jokes and slang in the
  other instructions would end up in pictures, and even here the files say that an image prompt is work.
- **Model preset** (`Preset`): a model with its settings under a name, an entry of `presets` in
  `config.json` (`configs` in older files, still read): model, LoRAs, steps, guidance, negative prompt.
  A LoRA in it is on (used for every image) or **optional** (only listed, to be switched on for a prompt), and can have a note. "Image model"
  means only a model of mlx-serve; image or video matters in Settings only, elsewhere it is plain which one it is.
  `media` says what it makes ("image" when missing, "video", "audio"): Settings has a list for each, an empty one is not shown, and a prompt offers
  only those for its own `media` (`Config.PresetsFor`, `Config.Preset`). "+ Use" adds those for images and video; one for video has no settings but the model. A name is there once in all three.
  `defaults` names, for each, the one used where no folder or prompt sets one (`default` in older files, still read). Optionally a
  colour (`color`, a fixed palette, chosen from swatches), shown as a thin strip at the right
  edge of its images in the history and behind its name under the picture,
  to tell drafts from finals.

## How it works

**Queue.** One stored queue (`jobs`) with two runners, each sending one request at
a time: "Ask AI" (lane chat) and images (lanes priority, for Generate, then
background: many images, ASAP unticked). mlx-serve answers chat between the steps
of an image, but makes images one after another, so more image runners would gain
nothing. When it has no memory for both models (503 `out_of_memory`), the refused
job waits until it can run alone, before anything new starts (`gate.go`). Refused
even alone, as another program uses mlx-serve, it is sent again every 3 seconds for
half an hour. Within
a lane, jobs of the same model run together. Until a job has progress of its own, its runner asks
`/v1/load-progress` twice a second, and while its model loads the card says so ("Loading the model,
12.3 of 20.1 GB, about 40 s left", with a bar where there is a count: chat models; image models
tell only that they start). A server without that route is not asked again until its address
changes. Jobs found running at startup are
queued again. Finished jobs stay as Recent on the Queue page, with what Ask AI was asked, until
"Clear history" there forgets them. Over the history of a prompt its running image and the buttons "Cancel N of
older revs" and "Cancel all N waiting" stick to the top (the running one goes on: it has its
own ×), its waiting images scroll away; each cancel gives a toast with Undo, which puts them
back in their places. The running card is redrawn at every step, so it is a region of its
own: a list redrawn under the pointer loses clicks. Deleting an image drops the waiting jobs that start from it (Undo brings
them back); a running one finishes.
Pause (❚❚ beside the running image, also on the Queue page; ▶ resumes) stops making images, for a restart that loses nothing
or to have the Mac for something else: the running one is finished ("pausing…", then "paused" with the slopglass frozen and no ads),
new ones only wait, chat jobs go on. It is `queue_paused` in `config.json`, so it stays over a restart until resumed. The button
acts on press, as its region is redrawn at every step.

**Settings.** Nobody edits `config.json` by hand; Settings does, at once and without a
restart (`Config.Update`, which keeps what it does not know, the file before as
`config.json.bak`, and the address a running server has). About lists these old copies and the database
before each upgrade (`database.v*.bak`, `store/oldcopies.go`): they still
hold what was deleted since, and the user should know they are there ("Kept history", with the
number of finished jobs, of questions to the AI and of deleted images and archive items Undo can still bring back; "Purge history…"
deletes them all, the Undos with their parked files, the jobs as "Clear history" of the Queue page, and compacts the
database (`Store.Compact`: FTS5 optimize, VACUUM, WAL truncated), as SQLite keeps deleted text in free pages;
About also shows the free space of the database, and names where copies may remain outside Sloppator). Code reads `s.cfg()` each time
and never keeps it. A new config holds only the usual address of mlx-serve. While there
are no model presets, `/` opens Settings, which asks `/v1/models` (and for a rescan, as mlx-serve
looks for new models only at its start) and makes a preset
of every model in `setup.go` that is there: the first in that list is the default
(the recommended Qwen-Image 2.1 Turbo 4-bit, then the 8-bit one, then others), however much memory there is. All LTX models get one too, for videos, 2.5 4-bit being the default there; other video models only with "+ Use". A name made for a model preset is never with its vendor: the name for people, or the last part
of the id, with a number when taken (`setup.Name`). mlx-serve shows names for people in its window but does not tell them, so `setup.Label` makes them
from the ids of known families ("Qwen-Image 2.1 Turbo 4-bit"): new models are a line there and one in its test. Drop it when the server tells them. The model id (its word for `ddalcu/LTX-2.5-MLX-Serve-4bit`) shows in the image details and in the settings of the next images. If nothing answers, the user
types the address. An API key is never sent to another address than its own. LoRAs are
full paths on the machine of mlx-serve, or aliases the server knows them by (anything not starting
with `/`, one word, `config.LoRAAlias`), so only their form is checked. A proxy such as mpd-llm
names them and lists them at `GET /v1/loras`, with the models they fit, a recommended strength, its
range and trigger words (`mlx.LoRAs`, asked with the models; mlx-serve has no list): the page of the
server lists them. The LoRA fields of a model preset suggest first what other presets of the same model have, so that
a path is typed only once, then what the server says fits the model or says nothing about, never what it says does not fit; choosing
one puts in its strength and its note (of the other preset, else the trigger words), and its row shows the rest. A preset can list any number, but
use 8 at once. Notes are a text for the user, copied and not shared between presets; they and trigger words are only shown, never put into a prompt. Their order is kept but
cannot be changed: it changes the image only slightly (same seed, tested 2026-12-19); newer versions of
mlx-serve take them only from their own machine (403). Renaming a model preset renames
it in folders, prompts and waiting jobs; images keep the old name.

**AI.** Write (empty editor), improve, describe an image. Asking moves the user nowhere and holds
nothing up, as an answer can take a whole day behind a long queue: the Ask field becomes one line
(`.aislot`) with the question, how long it waits and Cancel, then "Answer ready" with × and Review.
The answer slides up from the line over the picture by itself with its first words, as who waits for it does not want to
click (`.peek`, `setPeek` in `ask.js`): plain text while it is written, then the diff, with Retry, "Let's discuss this" and "Accept and generate". A click on the line, its chevron or Esc
closes it, and it stays closed for that question, also after a visit to another prompt; a page loaded anew begins with it closed.
Review is the full page, to edit or to copy parts: the text at the left, still to be edited, and the answer
at the right (above it in narrow windows), as a diff against the text as it is now, with a note when that changed since asking.
Its crossed-out words cannot be selected, so that a copy of a part gives only new text. Accept saves unsaved edits as a revision and then the
answer as the next one; "Accept and generate" ("Accept and request edit") then also does that with the bar as it is.
The other choice is "Generate my text" ("Request my edit") in the corner (`dropai`): the editor's text goes to the queue, the answer goes.
Leaving the full page or closing the panel rejects nothing. While neither shows, Generate leaves the answer alone. Discard, Accept (with the text before it) and Generate my text have
Undo (`aiUndo`, in memory). "Let's discuss this" (not in edits; `handleAIDiscuss`) leaves the
answer where it is and goes to the cards of a new, normal chat, begun by a message of who is clicked that is made here, not by the model: the text as it is in the editor, with the card of its prompt,
what was asked, the answer, and "What do you want to change then?". In edits, Request edit before the first
instruction, with the editor empty and only the Ask field filled, asks. In a
prompt with an empty editor (and "latest" beside Generate) Generate is off and Ask is the primary
button. Calls
are stateless; the fixed instructions come first to keep mlx-serve's prefix
cache useful. They are built in (`ai/instructions/`); a file of the same name in the stash's
`instructions/` replaces one (About lists them). Sloppator writes none there, so that a better
built-in one reaches every stash; reasoning is off and no temperature is sent, unless Settings say so (`chat` in the config).
Ready-made requests (`ai/requests.md`) and the user's own (`instructions/requests.md`
in the stash, a page of Settings, which "My AI requests" in the menu opens) are in the ⋮ menu between the Ask field and its button, with "Describe
image". In both files `# Prompts` or `# Edits` says what the requests below are for, and
each is `## Name` with its text; the menu has only the fitting ones. Those for prompts fill
the Ask field, to be changed before sending. Those for edits are finished instructions: they
go into the editor, below what is there, with the first [part] selected to type over it.
"Show built-in requests" (`hide_builtin_requests`, page "My AI requests")
leaves the ready-made ones out, there and on that page, never "Describe image". A failed request comes back into the Ask field,
and what is typed there is kept for each prompt until the browser tab closes (`sessionStorage`) or the user logs out. Titles and revision
notes take a request's first line, so start one with a short line.
Every question about a prompt that got an answer or failed is recorded (`asks`, `store/asks.go`, `webui/asked.go`) with the text it was about, the answer,
the chat model and what became of it (accepted as which revision, discarded, asked again, own text generated instead). "Asked" on
the page "My AI requests" lists them, each question once however often it was asked, with "Save as my request" and "Delete…". They outlive
their prompt, without the texts (a trigger); "Purge history…" clears them, "Clear history" of the queue does not. A cancelled question leaves no record. Chats are not in it.
Typing in the Ask field (arrow down in an empty one) suggests from what was asked before, in edits what was asked in edits
(`handleAskSuggest`, `suggest` in `ask.js`); never the ready-made requests, own or built in: with them it was chaos. Nothing is chosen by itself: Enter sends what is typed, until an arrow key chooses.

**Generating.** Seeds are random or typed; a typed seed stays with its prompt until cleared or the
browser tab closes (`sessionStorage`, as the Ask field), to compare revisions. So does the number of images beside Generate.
The selector beside Generate draws an older revision as it is and leaves
the editor alone; the button then names it, and typing goes back to "latest".
The settings of the next
images (steps, guidance, negative prompt, a checkbox and a strength for each LoRA of the preset: `gen.Override`, stored with the job) open upward from the chevron
beside Generate. They apply also while closed (no checkbox: what shows is what is sent): a line there says what they are,
with the model's own value in brackets where another is set, and "Reset changes" among the fields puts all back (Undo). They go when another model is chosen, stay with the prompt
as the seeds do, and can be saved as a new model preset.
Presets have
no size: there is one list for all, images and videos (`sizes`, edited in General settings as lines `WxH`), written into a
stash without one when it is opened, and never changed by an upgrade; saved empty, it is the built-in list again, whose shapes are those of the videos, so that
a video from an image cuts nothing off. The dropdowns group it by shape: square, landscape,
portrait, each from small to big (`sizeGroups`). A prompt opens with
the size used last in it, a new one with the first of the list; another model leaves it.

**Image details.** (`imageinfo.go`, `#imginfo`) They list all an image was made from, what the image shown has where that
differs, and what its model preset has now; lines that tell nothing are left out. They slide out of the bar with the
seed under an image in the history, and on the stage down from the line below the picture (that line, ⓘ or I), where they
follow the image shown, also big. A click on an image it was made from shows that.
"New prompt like this" there (`likeimage.go`) makes a prompt with the text of the image, after the prompt of the image, and fills in
its seed, size and what is not its model preset's own, so that Generate gives that very image; it says what cannot be kept.
Not for edits. "rev7" in the line below the picture opens the page of that revision with its text ("Read"); "Copy to clipboard" there is for
pasting it into this or a new prompt.

**Making an image again.** A panel (`#again`, `redrawpanel` in `again.html`) over everything but the history, as the page of a revision: the picture (small: the history has it too),
all its details and its text at the left, the settings at the right, in two halves, Redraw and Generate image. It stays open after its button, for the image it was opened from, so that the
results come in beside it and the next try is one change away; Esc, × or a click on an image closes it. No jokes in it: it is for work.
The new images belong to the image's revision, so they pile up beside it in the history, however old it is.

**Redraw** (`gen.Redraw`; the slot machine beside the picture, or a click on an image's size or model) is image-to-image from the
stored PNG, in another size, with other models (one image each)
or both. Its sizes are the same list; in another shape
mlx-serve keeps the middle and cuts off the edges, it never stretches.

- "Single ticket", the default, is one redraw with a strength of its own, 0.1 to 1, 0.5 to begin with
  (`gen.DefaultStrength`; the rows of variations always use that): sharper than 0.3, and it keeps the composition. The same
  request again only repeats the picture. A chain of redraws, each from the one before, was tried and taken out
  (2026-12-22: at 0.1 it piles up losses and turns ugly, at 0.7 and more it settles after one big change). A redraw of a
  redraw changes small details, such as accessories.
- "Pixel bumps" is a row of growing sizes (5 × 32 px) with the same seed, which change
  expressions, hair and other small details: the most rewarding to watch. Qwen-Image snaps sizes to 32 pixels, so smaller steps repeat images.
- "New seeds" is a row of random seeds, which the user finds often give rubbish.

**Generate image** (`gen.Regenerate`, `gen.Settings`, `gen/shuffle.go`; a click on "LoRA ×…", the steps, guidance or "negative" opens
it, with one try and the same seed; for an edit it is all there is) is the stored request from
scratch, with the same seed or a new one for each try, LoRA strengths up to ±0.4 away (never in
another order), and other steps, guidance or negative prompt, or with another model preset ("(same)" is the image's
own request): choosing one puts its steps, guidance and negative prompt into the fields and unticks Same seed ("(same)" ticks it), and its LoRAs
replace the image's unless they are the same ones (`againLoRAs`). The strengths of the LoRAs used are
fields of their own; the ± spread is there only when there are LoRAs. It refuses what
would only repeat the picture. LoRAs, tested 2026-12-20: the composition holds even
at ±0.2; for the user ±0.1 changed a smile and ±0.4 gave another person in a similar pose; another order alone changes about as much as ±0.02.
The image's LoRAs are ticked and the others of its preset are there to add (`againLoRAs`): the same seed with and without one shows what it does.

**Showing the result.** The image of Generate or "Request edit" comes to the stage by
itself and is not new, but only if it was the one image in the queue, before and after,
and the user has done nothing since (`mig:await` in `history.js`). Who watches sees it, who
does something else is not interrupted.

**Editing.** The request of Generate with `mode: "edit"` and the image. The size is like
that of the image (`gen.SizeLike`) unless one is chosen. Edits are not redrawn or
regenerated with another model, as their text does not describe the picture.
The slot machine makes one again (`gen.Regenerate`): the same change of the same image, still an edit, under its
revision, while that image is there.
Uploaded files are turned upright, into sRGB from a wider colour space (Display P3 of
phones, Adobe RGB: `pic/color.go`), and shrunk to 2048 pixels, the most a model
makes. HEIC photos (Apple) are read by the browser (only Safari can) and sent as PNG; Go has no
decoder for them. Ask AI has its own instructions for them (`edit.md`), and gets the
image to look at; a model that cannot see is asked again without it. "Describe image"
is about descriptions and left out.

**Videos.** (`gen/video.go`, `webui/video_test.go`, `static/js/video.js`) A first version, single clips of LTX. "Add video prompt" is there once there is
a model preset for video. There is one kind of video prompt; what is attached to it decides what it does. "Start images" at the end of the history take any number
("Add image…": a file or one looked at last), and "Begin" and "End" under one say what the next videos do with it (`StartUse` in `settingsjson` of the image; both on one image make a loop, neither lets it wait).
The first one added gets "Begin". Each video records the ids of those it was made from in its request, so changing the marks changes no history.
The film icon beside an image or an archive picture makes a new video prompt with it in the folder chosen (`newFrom`), or adds it to one of the video prompts changed last (at the bottom of that panel). mlx-serve cuts the image to the shape of the video, so the nearest shape is chosen
already (`VideoSizeLike`); the squares are not of LTX, but 640x640 works well (2026-12-24). Beside Generate are the sizes of the common list a video can have, multiples of 64 (`gen.VideoSizes`), and the length, 2 to 8 seconds; mlx-serve sends 768 MB of raw picture at the most, so
the biggest sizes cannot be that long (`CheckVideo`). The file is made while the frames arrive. The stage has the browser's own player, without its download; Space plays and pauses,
a second click in the history makes it big. Repeat is the top icon beside it (`mig.repeat`, per browser), off by default: a video plays once. It keeps playing while the stage is refreshed (`hx-preserve`). A video can be starred, flagged, deleted and copied to an archive. Collections stay for images, which are read at one's own pace: the order of clips is for a storyboard. "Continue this video" (`handleVideoContinue`, `video.js`)
is a side panel that shows a frame near its end, to see if it is good, with a slider for another one (`StartUse.At`, for joining later). It begins 5 frames before the last (`overlap`; 10 was tried, too often the hands were still moving there): a hint, as those are what the ghost view has to compare when the two are stitched. It asks where the next one that begins with it goes: into a new prompt after this one, with the text as a draft, the same size and length
(one prompt is one shot, with its tries in the history; a frame has one such prompt), or into this one, as a start image marked "Begin". Done at once without a word it was chaos. For longer stories than one clip, until there is a storyboard. The browser
takes the frame, as there is no decoder here; each frame of our files is whole. Not yet, hidden and refused:
making it again, an edit from it, and the settings of the next ones. Nor is Ask AI there; "Ask for help" marks the Video guy there, as a text for a video begins with an image. ▶ in the heading of the history plays all videos in the slideshow from old to new, without a gap (`showFilm`) and
each only to the frame from which the next one goes on (`watchCut`), with 3 frames left out at each side of a joint (`TRIM`), as clips can begin and end badly, and the sound of the one before fading out over the next (`fadeOut`); the picture is cut, as fading it over was seen more; at the end it stops, unless Repeat is on. So a history with the bad tries deleted is a film.

**Live updates.** One SSE stream per page (`/events`). Events are hints without
content; `live.js` fires them as `mig:<topic>` on `<body>` and regions refetch
themselves. Topics: `job`, `queue`, `images`, `prompts`, `seen`, `ai` (data: the prompt or chat), `flags`, `reload`. A change
calls `settle()`, which also notices changes made by another process.

**Stopping.** "Log out…" ("Stop Sloppator…" without a password) also offers to stop the
program (`/stop`), the same as Ctrl+C: the running job is queued again at the next start.

**Access.** Password login, CSRF cookie and token, Origin and Fetch Metadata
checks, a Host allow-list (`web.hosts`), strict CSP. Listens on loopback
(`web.listen`), also behind a local HTTPS proxy. `--listen`, `--hosts`, `--api`, `--api-key` and `--password`
save to the stash, alone or before `--web` starts; without a value they ask in the terminal
and fail where there is none, and an empty answer is the default, no key or no password (`--api-key` asks only when none is saved; Settings changes it). Nothing is
for one run only. A password is required
beyond loopback: `--web` asks for one when there is none. On loopback it is optional: without a `password` file there is
no login, but only `localhost` and loopback addresses are answered and proxied
requests are refused.

**Sandbox.** The Agent Sandbox of mlx-serve is a Linux VM of its own (Debian, arm64, root), a way to try Sloppator without
trusting it. It is known by `/.vz-init` (`sandbox.go`). A config made there, only a new one, gets the gateway of the VM as
the address of mlx-serve, and `0.0.0.0` to listen on, as mlx-serve brings only such ports to `localhost` of the Mac; so it asks for a password.
Its disk and `/workspace` (a folder of the Mac) are both virtiofs; SQLite with WAL works there, also after a
new start of the shell (2026-12-23). The VM is stopped with everything in it still running, so `--web` checks the database there first,
and does not start with a damaged one. "Reset Sandbox" deletes the disk, not `/workspace`, so the default stash is
`/workspace/sloppator-stash` there, unless `~/.sloppator` has one.

## Web UI

Columns: folders, prompts, the prompt itself, history. Selecting replaces only
what is to the right, and the selection is in the URL. The prompts column is
headed by its folder's path and ⋮ menu, the prompt by its name ("Prompt: …").
The sidebar button, always in the top left corner, shows and hides the folders (kept per
browser); dragging a prompt onto it shows them until the drop. "Queue" (the running image
and the slopglass, an hourglass of slime that sticks before it flows, counting down the images still to make, while it works; a click on the image opens its prompt or chat, on the slopglass the queue) and "Flagged" (dripping slop and their number, only while there
are some) stand above Settings and Help in the folder column; the ads stand right above them.
They open a page beside the folders, in place of all to their right (`?flagged`, `?queue`, `?chats`).

- The tree of folders (`folders.js`): the chevron of a folder with others inside folds it, its name only opens it; ← and → fold too when the
  keys are the column's. What is folded is kept per browser (`mig.folded`, by id). A folded folder counts the fresh drips of all in it, an open one
  only its own, so that the splash is on the folder to go to. Opening a folder unfolds what it is in, and scrolls its prompts to the first one with fresh drips. The two icons at the top expand or
  collapse all, also what the open folder is in: it is for going somewhere else. A drop on a folded one goes into it.
  The divider at its right makes the column wider (`mig.foldw`), 200 px is the least and the default (double click); the middle gives the room.
- The divider at the left of the history sets its width: a share of the window, kept per browser
  (`mig.histw`), so that it fits another monitor; a quarter by default (double click), and both sides
  keep a least width (the CSS of `.app`, `setHistw`). The slider in the heading sets the size of the
  thumbnails there (`mig.thumb`); archives share it, collections have another one (`mig.tile`).
  From 160 px they show all of the image instead of a square, and its revision before the seed, as its heading is
  soon out of view. Drawn bigger than the stored 256 px they
  become the full images, only near what is in view (`sharpen`), also on the Flagged page.
- Every slider for the size of tiles is the same control (`.tilesize`, described in `tiles.js`): `data-` attributes
  name its grid, its remembered size and the smallest tile. It has one stop for each number of columns, as
  nothing between shows; + and - step it too. Use it for new grids.
- Every tile among the prompts has a band at the bottom of its picture that tells by icon and word what it is and how much is in it:
  revisions, edits (a brush), images of a collection, items of an archive. While images of a prompt are in the queue, the band says how many
  wait instead, with a spinner on the one being made. With new images it opens at the oldest new one, as reruns of an
  older revision are not the newest images.
- After a click (or Tab) on an item of the folders, the prompts or the list of Settings, arrow
  up and down go through that column and left and right fold and unfold a folder, else do nothing; after any other click,
  also elsewhere in those columns, left and right go through the images and up and down
  to the image at the same place in the newer or older revision. An item opens
  when the keys rest on it, so that the new images of those passed stay new.
- A column that goes on fades out at that end, at the bottom and under its heading, as the slop pit does at its right: it tells
  in which direction there is more (`fadeCol` in `history.js`).
- A heading opens its thing, icons beside it act on it.
- The heading of the history has the actions on all of it as big icons, like those beside the picture: the
  slideshow both ways and Select after the title, where no width moves them, and the size at the right. ◀ and ▶ play
  the way the ← and → keys go everywhere, to newer and to older images (a collection only forward); in the
  slideshow the images are numbered by age, 1 is the oldest, so that a number stays when new ones come. Only a mode opens a second row, with
  its options; one mode at a time, its icon looks pressed.
- Settings (`?settings=` in the URL) takes the place of the prompts and of all to the right:
  a list (My AI requests, General settings, LLM API endpoint right above the model presets; About at the bottom of the column, where many presets do not push it out)
  and the page of the chosen one. Dialogs are for short questions. The endpoint page, shown first, has the
  address of mlx-serve, all its image models under their names for people and model ids, to use them from there, and
  the chat model; "Diagnostics…" beside Connect shows its answer to `/v1/models` as it came,
  the JSON indented, from the saved address with its key. A page never waits for the server: it shows the last answer, and where
  that is old asks from the browser, with a spinner, which replaces only the parts that
  depend on it. A name is asked only when a model is in use already; then its page
  opens. Save shows once something is changed, and leaving asks. The folder one came from
  opens with the prompt that was open in it.
- "Edit image" opens a page that asks for the image: a file, or one of the 24 images and
  archive items looked at last (`viewed_at`, not part of `Stamp`). The brush beside an image skips it: a new edit with that image. It asks for the folder first (side panel, the one visited last on top), as a click alone made too many by accident.
  Deleting an edit goes back to the image of the stash it was made from, if that is still there.
  The page says in red that real people must have given their permission: keep it visible.
  It stands there alone for 4 seconds before the upload area comes, so that people stop to think.
  "Edit this one next" under a result goes on from there; a brush in the bottom left corner marks that image in
  the history, as it does edits among the prompts.
- Search: a field under "Sloppator" at the top of the folder column, outside the refreshed
  region and `hx-preserve`d, as it is typed into while the page is replaced. It asks for the whole
  page after a pause; the results are a page beside the folders (`?search=`, `webui/search.go`,
  `store/search.go`): prompts by the text or note (what Ask AI was asked) of any revision, or the title, one row each with the
  best revision's snippet and the other matching ones folded under it (newest first; kept open
  over refreshes in `search.js`), then folders, collections, archives and archive items by name, and chats by their messages and title (a click opens the message, `#m<id>`). All words must be
  there, the last also as a prefix, `"…"` a phrase; every term is quoted, so nothing typed is FTS5
  syntax. A click opens the newest image of that revision, or its text. The first search of a
  row is a new history entry, the next replace it. An image or archive file name (its uuid) goes
  there. `/` goes to the field, Esc goes back, arrows go into and through the results.
- "Add folder" and "Add image prompt" (a button, as it is used most) are at the bottom of their columns, however long the list
  above is; only the ad and the running image push "Add folder" up. "Edit image", "Add collection" and "Add archive" are muted rows under the latter, as "Add folder" is. What belongs to the whole stash (Settings, log out) is at the bottom of the folder column:
  visible, not in a menu. A folder inside a folder is added in its row's ⋮ menu.
  "Add folder" becomes a field in its place (`#newfolder`), also from that menu ("New folder in Comic"); outside the region of the folders, as it is typed into.
- `--web` gives a new stash the folder "Experiments" (`store/example.go`) with one prompt to
  generate, a sloppator (a brushtail possum), and no more: who wants it gone deletes it without thinking. `/` opens the first prompt while the stash has no images, so a
  new user's first click can be Generate. Deleted, they stay deleted.
- A click on an image in the history shows it; one more on the same spot, slow or fast, or a click on the
  picture on the stage, lays the stage over everything but the history, until another click on either, or Esc.
  Meanwhile a click on another image shows that one as big: made for going through lots of images without
  moving the mouse. (While selecting, a double click does it.)
  Big, it has icons in its top left corner to zoom in, out and to fit (`+`, `-`, `0`); zoomed in, dragging or the wheel
  moves it. Zoom and place stay with the next image, to compare the same detail, until the big view closes. Space does both, outside text fields. Dragged down
  or up, the picture gets bigger or smaller, as with the divider. The white beside it
  does nothing.
- A new image has a slop drip in its corner (`slopdrip.go`), a quarter of its width, drawn from its uuid: no two are alike, and an
  image has the same one in the history and in the slop pit.
- The slop pit (`#sloppit`, `webui/sloppit.go`, `sloppit.js`) is a row under the history with the new images of all prompts, oldest first, fading
  out before their number; nothing is there when nothing is new. A click shows one big and takes it out of the row, so that the next comes
  under the pointer. The number, with a chevron under it, is the button for more rows (kept per browser). Only then, at the top and far from
  it, against accidents, is "Mark all as seen" (an eye, Undo). J goes to the next new one in the order
  they were made, also in another prompt, and at the end to the oldest left; Shift+J goes back. Big stays big. It goes on from
  the image chosen last, not from the one that comes to the stage when that is deleted, so that none is passed over. A run of jumps is one
  step for the browser's Back; so that deletes do not break it, they replace the address instead of adding one.
- F and J are the keys with the markers: flag with one index finger, next fresh drip with the other, without looking. Keep
  them there.
- Secrets (`secrets` in `keys.js`, for vim users) are for people to find. They only say something and never do anything, so that nobody loses work by a joke.
- Other adding and rare actions live in ⋮ menus, not in headings. A menu is the
  `<template>` inside its button, shown in the shared `#menu` popover, so that a
  refresh of the column does not close it. A click that closes a menu does
  nothing else.
- Select (`.selecting` on `<html>`) is how many images are deleted, flagged, collected or copied to an archive at
  once. A click picks, with Shift a range, on a revision's heading all of it; All and Invert (pick the good
  ones, delete the rest). The arrows still show images, also big, and Space picks the one shown; Delete is for
  the picks. An action clears the picks and stays in the mode; Esc, Done or another prompt ends it. Picks are
  numbered in the order of the clicks (All and ranges: oldest first), which is the order a collection gets them in.
- A collection takes the place of the prompt and the history: a page of numbered
  tiles to drag into order. A click, Space or Enter reads from that image in the
  slideshow, Esc comes back. "Add to collection" (`addto.go`, also "Copy to archive…" and "Move to folder…") is
  the side panel with a row for each, those changed last first: a click on one does it, and the first has the focus, so
  that Enter is enough. A new one goes into the folder of the prompt (of flagged images, which are from anywhere: the one visited last), unless another is chosen there. "Add images…" on its page splits it:
  the images of one prompt, chosen from a tree in the side panel, come to the right (`from` in the URL), to be
  dragged to their place, or all at once ("Add all N": those not in it yet, at its end, oldest
  first). One tile size for both, each half scrolls by itself;
  "End editing" closes it. History is newest first, a collection reads forward.
  "Scroll" beside Read shows it as one long strip: all images of one width (+ and -,
  kept per browser), nothing between them. The mouse can pull it, for a poor wheel
  over a remote desktop. A tile, Space or Enter opens whichever
  of the two was used last.
- The actions on the image on the stage are big icons at its left, top to bottom and in more
  columns where the height runs out (a grid), delete in the bottom left corner; drawn in
  `templates/icons.html` with one line width, filled where a state is on (star, flag); the picture
  can still be made small; nothing there hides it. Below it a line of what it was
  made from, each part a link.
- Ask AI, the text and Generate are a box each, with text buttons at the right in one column of the same width
  (`.actcol`); the user finds them more readable than icons there. The text has Save changes and Show changes (only with unsaved
  changes, which its top right corner says) and at the bottom Full page (`.fullpage`): text, Ask AI and Generate over everything but the
  history, by CSS only, as the field and its undo stack must stay; Esc or a click on an image goes back.
  Generate is one line of fields (model, size, seed, count, ASAP, revision), its big button always in the corner. The line
  above says what the next images will be made with, bold what is not the model preset's own, with the chevron at its end. That opens the
  settings (`.adv`) above both, so nothing moves under the pointer, as high as they need and no higher:
  the text gives the room, down to five lines, then the picture, down to its smallest.
- Buttons say what they do ("Delete prompt", "Save changes") and hide when they
  have nothing to do.
- The notice of a delete (`#toast`, `hx-preserve`d, so it stays over page changes) shows
  thumbnails of what its Undo brings back, from where they are parked (`/undo/<token>/<n>`).
  Deletes while it shows join it: one Undo for all, 15 seconds from the latest. Its × makes
  them final at once, files too.
- A click on a revision in the history opens its page (`#diff`, `revisionPage` in `views.go`, `diff` and `view` in
  the URL) over everything but the history; another one, Esc, × or a click on an image closes it. An older one begins with
  its changes up to the current one, the current one with its text ("Read"); its changes are those since the one before,
  or another chosen there; that list marks with = the ones with the same text, and tells which others are the same, for who goes back and forth. At the bottom is where else exactly this text is, in all prompts
  (`SameTexts`, looked up, nothing stored). Changes always read from old to new. Nothing chosen there is remembered: that was not useful.
  "Read" shows only headings, lists and bold (`promptMarkdown`), all else as typed, also HTML tags and `<lora:…>`, as
  it can matter to a LoRA; "Raw" is the exact text.
- "Show changes" compares the editor with the current revision, whitespace
  always marked: there is no mode to hide a changed line break. It is a panel like the page of a revision (in `#again`),
  with "Revert changes", and closes when nothing is unsaved any more.
- While the queue works, sloppator advertises itself over the queue, in the folder column: `static/slogans.txt`,
  a line each, two or three lines high in the narrow column. Silly is right here. General
  settings turns it off (`hide_ads`); × only until tomorrow, in that browser. Shown in
  random order; the file is in the order they were written.
- Glowing green (`#7dff1f`) means a fresh, hot, new drip and nothing else: slop drips, splashes. The one exception is the + of
  "Add image prompt", where the next one begins. Used for more, it would stop catching the eye.
- Colours are the tokens at the top of `app.css`: swamp greens, what the user asks the AI on
  blue (`--ai`), what the AI says on slop green (`--slop`), in Ask AI and in Chats, so that neither passes for the editor, nearly neutral
  around images, text contrast at least 4.5:1 in light and dark.
- The cursor begins at the end of a text that is in a field already, never at its start (`entered` in `fields.js`).
- No spelling or grammar checks anywhere: `spellcheck` and `writingsuggestions` are off on `<html>`,
  and `fields.js` marks every field against extensions (Grammarly), as they send the text away. Ask AI
  fixes the text.
- English only, desktop browser first.

Traps:

- The editor is a plain `<textarea>`, and its undo stack must survive. It is
  `hx-preserve`d and never inside a refreshed region. New text goes in with
  `execCommand('insertText')` (`mig:settext`), never `.value`, and only while
  the field is visible.
- Templates write `<textarea>` plus a newline before the text: the HTML parser
  drops the first newline.
- A region is replaced at any moment. State that must survive goes on `<html>`,
  in a CSS variable or in a script, and is put back after the swap. Do not put a
  button into a region that an autosave swaps: it can vanish under a click.
- Browsers read response headers as Latin-1: text in `HX-Trigger` goes through
  `headerJSON`.
- New `<img>` elements are blank until decoded, which flickers. `live.js` puts
  the old elements back after a swap and holds the old stage picture.
- What is typed while a request runs is lost if its answer replaces the field. Where the
  answer can take seconds, turn the fields off (`hx-disabled-elt`).
- An instant answer can beat the region that waits for it (see `load delay` in
  `ai.html`).
- In browser tests, wait until htmx has bound the swapped content; a click
  right after it appears is lost.

## Learned about the models

Tested 2026-12-18 with Qwen-Image 2.1 Turbo 8-bit:

- A seed repeats an image only with everything else equal. Another size or
  guidance gives an unrelated picture; resending the same request gives the same
  bytes.
- One added line break keeps the layout but changes details. Markdown or prose
  matters less than line breaks, and markup is not drawn into the image.
- The negative prompt acts only with guidance above 1, and even then barely.
  Turbo models run without guidance, so it does nothing there.
- Edits (2026-12-20, also FLUX.2 klein and full Qwen-Image 2.1 can; Krea cannot): what is
  not asked for stays practically the same. Swapping or removing a thing works at
  once. An extra arm went alone with one seed of three, the others took its neighbour too:
  say exactly which one, and try a few seeds. 16 s at 768x768, 92 s at 2048x1536. There is no
  mask, mlx-serve refuses one.

LTX 2.5 4-bit (2026-12-24, 704x448, one stage, 8 steps): 4 s of video with sound take about a minute.

- It does what the prompt tells in the order told, sounds too. Prompts as its makers want them: one paragraph in the present tense, only what is seen and
  heard, with the shot, the camera and the sounds in it.
- For a person (the user, 2026-12-24): first an image already in motion, not posing, then the video with the same text, two or three small, slow
  moves, the camera and the sound. With the same seed that went much better than vague text. Many or fast moves from text alone gave
  four hands and flipping faces. The rest is gambling with seeds.
- A rider in a river ford (the user, 2026-12-24) went very well: a helmet hides the face, water has no wrong shape. Best was a text in three paragraphs: the picture, then one plain sentence
  with what happens and why ("The rider is tired, so he drops the bike into water and walks away cursing"), then the camera and the sound. So neither one paragraph nor small steps are a must.
  Told what only a wheel does, the bike stays in place; told that the wheel is not spinning, it spins more.
- A storyboard is ours to make, the server knows only single clips: each shot is a request that begins with the last frame of the one before, which
  comes twice and is left out once. The joint is smooth in the picture, only a trace brighter after it. The sound begins anew in each shot.
- An end image (2026-12-24, 2 and 4 s): it is reached without a jump, a third of a second or more before the end, then all stands still. How depends on the two pictures. From one shot, with a way that can be filmed (gone from
  the table, turning the head away and back, the same picture at both ends as a loop), it acts it out. An apron of another colour changes by itself; told in the text (it looks down, the cloth turns red), it becomes a little scene. A quite different picture
  (kitchen to forest) is only faded over, for a second or two, whatever the text says about transforming and "without cuts". So make the end image as an edit of the first one.
- Previews come at each step, but tiny (22 pixels wide), good for the mood only.
- The sound is 16 kHz stereo and a thirtieth of a second shorter than the picture: fill it up before joining. The "total" of the
  progress is wrong while the prompt is read.

Instructions for a small chat model (2026-12-23, Bonsai 2 27B 2-bit):

- What is left out counts more than what is put in, as in prompts for turbo models. Told "answer with an image prompt" in one file and "but
  you do not" in the next, the Support guy still painted castles; not given the first one, he stopped.
- Several characters with one job each do better than one that is told everything.
- An example of the answer works where a rule does not, and what is said last wins.

## Plan

Data model, web shell, browsing and editing, queue and generation, AI and
collections, search, chats and a new look of the middle panel are done. Next:

1. Panels over everything from the left edge to the history, instead of big dialogs; what needs the picture
   in view stays in the middle (writing, asking, settings of the next images). One at a time, closed by Esc, × or a click on an image.
   Done: the page of a revision (more actions there: generate it, a new prompt from it, delete), making an image again (redraw, generate), "Show changes". The side panel (`#side`, `panels.js`) over the right half, for what is
   done with things that should stay in view, with chips and rows to click: "Regenerate…" of the Flagged page, "Add to collection…", "Copy to archive…", "Move to folder…", "Add images…" of a collection, the settings of a folder. The answers of Ask AI are on the full page of the text.
   What deletes, and log out, stay dialogs, and "Diagnostics…", to stick out. So does a new model preset
   for now: if mlx-serve comes to tell more about its models, that will change more than the dialog.
   Then the settings of the next images (seeds, count and the rest) as a
   draft in the database instead of the browser.
2. Edits: more reference images ("the hat from image 2"), making a finished edit
   bigger.
3. Video: single clips are there (see Videos). Next Ask AI with instructions of its own, for a text alone and for one with a start image, a storyboard, and what is still
   refused there. Then sound (effects first), also as items of archives. The database has the place for it, much of it unused so far: `media` ("image", "video", "audio")
   on prompts, images, archive items and questions, a model preset of a folder for each (`folder_presets`), and a second text for lyrics. For models whose text
   names several pictures (`<Picture 1>`) the start images need an order and numbers. References to archive items were planned instead and taken out: copies in the prompt do not break.
   mlx-serve sends a video as raw frames and raw sound, so `clip` makes the file, without ffmpeg (hundreds of MB to install): H.264 Constrained Baseline with every
   frame whole (any of them can be cut at or taken out, and they are made in parallel), lossless FLAC (each frame names its rate, else QuickTime is silent), the head first. Patents on so old a part of H.264 are gone or nearly;
   never H.265. Its tests compare with ffmpeg to the bit where it is installed, and are skipped elsewhere. Chromium and QuickTime play it (2026-12-24), Safari is to be tried.
4. Fresh starts, before it is shown to anybody: a new user with only the README, from the download to the first
   image, several times; what makes them stop and think gets fixed.

Then Select in archives as in the history: delete, copy to another archive, move to the beginning or the end.

Maybe later: captions in collections, two pages of them at once, dragging images from the history onto a
collection; filter and compare as modes of the history.

Ask AI and the chats both have their own uses: Ask AI for careful work (one line of a long prompt, the diff, edits of images), a chat to
find out by talking what one wants. "Let's discuss this" and "Ask for help" lead from one to the other.

Experts: mates that know one thing, such as painting or manga (ink lines, screentone, speech bubbles), set on a folder and inherited
like its model preset, so that "Let's discuss this" goes to the one of the folder. A folder with a manga model, its LoRA and the guy who
knows its trigger words is a small studio, set up with two choices. First write one or two by hand (a file is enough) and see if they beat the good bloke.

Also later: chats with hands, done safely. The model only proposes, with markers in the text of its answer, which Sloppator shows
as chips in the sentence; Sloppator acts, and only after a click. Markers are easier for a small model than tool calls (test that first).
In this order:

1. "New prompt from this", done (see Chat).
2. Looking: search the prompts and answer with chips that open them.
3. Changing: make a folder, move, rename, flag, add to a collection. A click shows a preview below the line, with "Do it" and ×;
   then the chip has a tick and Undo.

- A short, fixed list of actions, each checked. A broken or unknown marker stays plain text.
- Never deleting. Flagging is the most it can do; the user deletes.
- Sloppator writes the chip and the preview, from the action itself, never the model: it could say one thing and do another.
- Only markers in the model's answers count, not in questions or pasted text. A chip whose thing is gone says so.
- Looking and changing are off until switched on for a chat, so that a mate from a stranger cannot begin to ask for things.
- No shell, no files, no internet, whatever is asked.
