# Sloppator: notes for agents (and the odd human)

Single-user web UI for making images with
[mlx-serve](https://github.com/ddalcu/mlx-serve): write and version prompts,
generate many seeds cheaply, keep the good ones, rerun the weak ones later.
Go, SQLite, htmx, one small script. This file holds the rules, the design and
the plan; keep it true when you change something it describes.

## Rules

- **Never lose the user's data.** A stash (below) is never wiped. A change of
  `schema.sql` needs a step in `go/internal/store/upgrade.go`; a released step
  is never edited.
- **A database in use is never copied as a file**: `VACUUM INTO`, as `--backup` does.
- **Never test on the default stash.** Use `--stash=` with a scratch folder, or
  a scratch `HOME`, its own `web.listen` port and a fake mlx-serve. Try schema
  upgrades on a copy of a real database.
- **Prompt text is sacred.** No trimming, reflowing or normalizing between
  editor and model: one line break changes the image. The only conversion is
  `\r\n` to `\n` where text enters.
- **History is immutable.** Versions are only added (or deleted by the user);
  an image records everything it was made from, so later edits of config
  or prompts never change what an old image says.
- **Nothing inline in HTML.** The CSP forbids inline script and style. Set CSS
  variables from `app.js` when a value is dynamic.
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

A new or updated Go module, or htmx: update `NOTICE` with its license. `LICENSE` and `NOTICE`
are copied to `go/internal/webui/static/*.txt`, so that a program passed around alone has them
(Settings, About); a test compares them.

## Code

    go/cmd/sloppator/    the command: --web, the settings --password, --listen and --hosts (password.go asks for them), --stash, --doctor (checks in store/doctor.go, read-only), --backup (store/backup.go); oldhome.go moves ~/.migwebui (the old name)
    go/internal/config/  config.json: reading, and changing it from Settings (edit.go)
    go/internal/setup/   the first models of a new stash
    go/internal/store/   SQLite, image and archive files, jobs, upgrades; all the SQL is here
    go/internal/pic/     image files the user brings: limits, upright photos
    go/internal/mlx/     HTTP client of mlx-serve (images, chat)
    go/internal/gen/     one image: config + prompt to request, replay, upscale
    go/internal/ai/      chat tasks and their instruction files
    go/internal/webui/   server, auth, events, queue runner, handlers, templates, static

`mig:` events and `mig.` localStorage keys come from the old name and stay.

## Words

- **Stash**: one folder with everything: `config.json`, `password`,
  `instructions/`, `database.sqlite`, `images/`, `archive/`. Default `~/.sloppator`, another
  with `--stash=DIR` on any command. Stashes are independent; cookies are named
  after the port and a mark from the password hash, so that logins do not replace
  each other and the name tells nothing about the stash.
- **Folder**: nested to any depth, ordered by hand. Its only inherited setting
  is the config (nearest set one wins). Names are any text
  without `/`, 64 characters at most, unique among siblings (ignoring the case of a-z). Users name the levels; the app gives them no meaning.
- **Prompt**: an item in a folder, shown as its image. Has versions, images, a
  draft and optionally its own config. Addressed by id; the
  title is only for show.
- **Edit**: a prompt whose text says what to change in an image (`kind` `edit`, set when
  it is made, never changed). It begins with its **start image**, a copy of a file or of an
  image of the stash, attached to version 0, which has no text: everywhere that number
  means "no text yet". Both go only with the prompt. `base_image_id` is the image the
  next edits start from, NULL the start image.
- **Version** ("revision" and "rev7" in everything the user sees; `version` in
  code, database and URLs): immutable text with a source (`edit`, `ai`, `describe`,
  `restore`, `cli`, `copy`; the history says "edited", "by AI" and so on, as `edit` would pass
  for an edit of an image) and a note. Made by "Save changes", by Generate when
  the text differs and by Accept (`restore` and `cli` are from older builds). An old one is
  generated with the selector beside Generate, or copied with "Copy to clipboard". Typing only autosaves the draft.
- **Image**: belongs to one prompt and the version it was made from. Named by a
  UUIDv7: `images/YYYYMMDD/<uuid>.png` and `.thumb.jpg`. Nothing is written into
  the PNG; the uuid is the link back. One star per prompt picks its tile.
- **Flag**: an image picked into one list of the whole stash (`flags`, with its own order,
  `store/flags.go`), from the flag in a thumbnail's top right corner or F. The Flagged page
  (`?flagged`, `webui/flags.go`) shows them as numbered tiles to drag into order, and acts on
  all at once: add to a collection (in that order), "Clear all flags" (Undo; the images stay), or "Regenerate…"
  with another image model (a dialog; the model and "Clear their flags", on by default, are
  remembered per browser): `replay` with `config_name`, the image's text, seed, size and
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
- **Archive**: items of its own (photos for now), a safety copy against deleting
  something by accident. An item of a folder like a collection (`store/archive.go`,
  `webui/archive.go`), but it owns copies: an upload (cleaned and shrunk like an edit's
  start) or "Copy to archive…" (beside the picture, and in the picks of the whole-page
  history) makes a new file under a new uuid, in `archive/<archive id>/`, so that one
  archive can be taken from the stash without Sloppator. A file never moves: another
  archive gets a copy of its own. Deleting a prompt keeps them; deleting an item asks (it is
  the safety copy) and has Undo, joined as image deletes are (later for videos too), deleting the archive or its folder asks and takes the files.
  An item has a name, only a label, to organise them: the uploaded file's name, or for a copy
  of an image its prompt and revision ("Hero rev3", `Store.ImageLabel`, fixed when copied);
  a click on it renames it, and search finds it.
  The brush on an item makes a new edit of it, last in the archive's folder. Its tile counts "items",
  as sounds and more come later. No duplicate check yet.
- **Chat**: a conversation with the chat model about anything, not tied to images
  (`store/chats.go`, `webui/chats.go`): "Chats" above Settings opens a page beside the
  folders (`?chats`, `?chat=ID`), the list on the left. A question is stored at once and
  queued in the chat lane as `{"task":"chat","chat_id"}` (no text in the job); the answer
  comes whole as the next message, no streaming (the user finds text typing itself out
  annoying): a spinner with counting seconds and Stop instead. Sent: the chat instructions,
  a line Sloppator adds after them, also after the user's own (`ai.About`: the model, "served by
  mlx-serve" when its `owned_by` says so, and where it runs as its address tells, `mlx.Place`:
  this computer, the local network or the internet, and so whether the talk leaves it),
  then the whole conversation. Answers show as Markdown (`webui/markdown.go`, a small
  subset, escaped, links as text). A failure or Stop shows with "Try again". "Delete chat" (top right) asks,
  no Undo. Found by search.
- **Config** ("image model" in the UI, `Preset` in code): a named entry of
  `config.json`: model, LoRAs, steps, guidance, negative prompt.
  `default` names the one used where no folder or prompt sets one. Optionally a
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

**Settings.** Nobody edits `config.json` by hand; Settings does, at once and without a
restart (`Config.Update`, which keeps what it does not know, the file before as
`config.json.bak`, and the address a running server has). About lists these old copies and the database
before each upgrade (`database.v*.bak`, `store/oldcopies.go`): they still
hold what was deleted since, and the user should know they are there ("Kept history", with the
number of finished jobs and of deleted images and archive items Undo can still bring back; "Purge history…"
deletes them all, the Undos with their parked files, the jobs as "Clear history" of the Queue page, and compacts the
database (`Store.Compact`: FTS5 optimize, VACUUM, WAL truncated), as SQLite keeps deleted text in free pages;
About also shows the free space of the database, and names where copies may remain outside Sloppator). Code reads `s.cfg()` each time
and never keeps it. A new config holds only the usual address of mlx-serve. While there
are no image models, `/` opens Settings, which asks `/v1/models` (and for a rescan, as mlx-serve
looks for new models only at its start) and makes a config
of every model in `setup.go` that is there: the first in that list is the default
(the recommended Qwen-Image 2.1 Turbo 4-bit, then the 8-bit one, then others), however much memory there is. If nothing answers, the user
types the address. An API key is never sent to another address than its own. LoRAs are
full paths on the machine of mlx-serve, or aliases the server knows them by (anything not starting
with `/`, one word, `config.LoRAAlias`), so only their form is checked. A proxy such as mpd-llm
names them and lists them at `GET /v1/loras`, with the models they fit, a recommended strength, its
range and trigger words (`mlx.LoRAs`, asked with the models; mlx-serve has no list): the page of the
server lists them, and the LoRA fields of an image model suggest them, those that fit first; choosing
one puts in its strength, and its row shows the rest. Trigger words are only shown, never put into a prompt. Their order is kept but
cannot be changed: it changes the image only slightly (same seed, tested 2026-12-19); newer versions of
mlx-serve take them only from their own machine (403). Renaming an image model renames
it in folders, prompts and waiting jobs; images keep the old name.

**AI.** Write (empty editor), improve, describe an image. Every answer is a
proposal shown as a diff. One shortcut, in edits only: Request edit before the first
instruction, with the editor empty and only the Ask field filled, asks; the answer shows as
always, and its "Accept and request edit" also requests the edit with the bar as it is then (`app.js`). In a
prompt with an empty editor (and "latest" beside Generate) Generate is off and Ask is the primary
button. Accept saves unsaved edits as a version and then the
answer as the next one; Discard leaves the draft alone. While a proposal shows,
Save, Show changes and Generate are off, as they would act on text it hides. Calls
are stateless; the fixed instructions come first to keep mlx-serve's prefix
cache useful. They are built in (`ai/instructions/`); a file of the same name in the stash's
`instructions/` replaces one (About lists them). Sloppator writes none there, so that a better
built-in one reaches every stash; reasoning is off and no temperature is sent, unless Settings say so (`chat` in the config).
Ready-made requests (`ai/requests.md`) and the user's own (`instructions/requests.md`
in the stash, a page of Settings, which "My AI requests" in the menu opens) are in the ⋮ menu beside the Ask field, with "Describe
image". In both files `# Prompts` or `# Edits` says what the requests below are for, and
each is `## Name` with its text; the menu has only the fitting ones. Those for prompts fill
the Ask field, to be changed before sending. Those for edits are finished instructions: they
go into the editor, below what is there, with the first [part] selected to type over it. A
file from before there were types counts as all prompts, and is rewritten only by Save. "Show built-in requests" (`hide_builtin_requests`, page "My AI requests")
leaves the ready-made ones out, there and on that page, never "Describe image". Ask hides the image, to make room for the answer; it stays hidden until
a click in the history (there is no other way back: the × that hides it stands beside it). "Describe image" leaves it. A discarded or failed request comes back into it,
and what is typed there is kept for each prompt until the browser tab closes (`sessionStorage`) or the user logs out. Titles and version
notes take a request's first line, so start one with a short line.

**Generating.** Seeds are random or typed; a typed seed stays with its prompt until cleared or the
browser tab closes (`sessionStorage`, as the Ask field), to compare versions. So does the number of images beside Generate. "Advanced" changes steps, guidance, the negative
prompt or LoRA strengths for the next images only (`gen.Override`, stored with the job);
they apply while it is ticked, until another model is chosen, and stay with the prompt
as the seeds do, and can be saved as a new image model.
ⓘ beside an image lists all it was made from, and what its image model has now where that
differs. The selector beside Generate draws an older revision as it is and leaves
the editor alone; the button then names it, and typing goes back to "latest". Image models have
no size: there is one list for all (`sizes`, edited in General settings as lines `WxH`), written into a
stash without one when it is opened, and never changed by an upgrade. A prompt opens with
the size used last in it, a new one with the first of the list; another model leaves it. Tiles in the history show their seed. Redraw (`upscale` in code
and database; a click on an image's size or model) is image-to-image from the
stored PNG at strength 0.5, in another size, with other models (one image each)
or both; the result belongs to the same version. Its sizes are the same list; in another shape
mlx-serve keeps the middle and cuts off the edges, it never stretches. "Tickets" (5 by default, up to 20) is a chain, at
strength 0.5 (tried 2026-12-22: 0.1 piles up losses and turns ugly, 0.7 and more settle after one big change): each redraws the image of the one before (`gen.Spec.Then`; the runner queues the next first in
its lane when one is done), as the same request again would only repeat the picture. A redraw of a
redraw changes small details, such as accessories (seen 2026-12-22).
It can also make a row of variations: growing sizes ("Pixel bumps", 5 × 32 px, the default: the most rewarding to watch) with the same seed, which change
expressions, hair and other small details, or random seeds, which the user finds often
give rubbish. Qwen-Image snaps sizes to 32 pixels, so smaller steps repeat
images. "rev7" beside them shows the text; "Copy to clipboard" is for
pasting it into this or a new prompt. The other half of the dialog, "Generate image" (the recycle icon
beside the picture opens it, with one try and the same seed; so does a click on "LoRA ×…", the steps, guidance or "negative"), is `replay` (`gen.Settings`, `gen/shuffle.go`): the stored request from
scratch, with the same seed or a new one for each try, LoRA strengths up to ±0.4 away (never in
another order), and other steps, guidance or negative prompt, or with another image model ("(same)" is the image's
own request): choosing one puts its steps, guidance and negative prompt into the fields and unticks Same seed ("(same)" ticks it), and its LoRAs
replace the image's unless they are the same ones (`replayLoRAs`). The strengths of the LoRAs used are
fields of their own; the ± spread is there only when there are LoRAs. The new images belong to
the image's revision, so they pile up beside it in the history, however old it is. It refuses what
would only repeat the picture. LoRAs, tested 2026-12-20: the composition holds even
at ±0.2; for the user ±0.1 changed a smile and ±0.4 gave another person in a similar pose; another order alone changes about as much as ±0.02. Plain replay (the exact stored
request) has a route but no button: it confused people.

**Showing the result.** The image of Generate or "Request edit" comes to the stage by
itself and is not new, but only if it was the one image in the queue, before and after,
and the user has done nothing since (`mig:await` in `app.js`). Who watches sees it, who
does something else is not interrupted.

**Editing.** The request of Generate with `mode: "edit"` and the image. The size is like
that of the image (`gen.SizeLike`) unless one is chosen. Edits are not redrawn or
regenerated with another model, as their text does not describe the picture, nor made by "generate many".
The recycle icon makes one again (`replay`): the same change of the same image, still an edit, under its
revision, while that image is there.
Uploaded files are turned upright, into sRGB from a wider colour space (Display P3 of
phones, Adobe RGB: `pic/color.go`), and shrunk to 2048 pixels, the most a model
makes. HEIC photos (Apple) are read by the browser (only Safari can) and sent as PNG; Go has no
decoder for them. Ask AI has its own instructions for them (`edit.md`), and gets the
image to look at; a model that cannot see is asked again without it. "Describe image"
is about descriptions and left out.

**Live updates.** One SSE stream per page (`/events`). Events are hints without
content; `app.js` fires them as `mig:<topic>` on `<body>` and regions refetch
themselves. Topics: `job`, `queue`, `images`, `prompts`, `seen`, `ai` (data: the prompt or chat), `flags`, `reload`. A change
calls `settle()`, which also notices changes made by another process.

**Stopping.** "Log out…" ("Stop Sloppator…" without a password) also offers to stop the
program (`/stop`), the same as Ctrl+C: the running job is queued again at the next start.

**Access.** Password login, CSRF cookie and token, Origin and Fetch Metadata
checks, a Host allow-list (`web.hosts`), strict CSP. Listens on loopback
(`web.listen`), also behind a local HTTPS proxy. `--listen`, `--hosts` and `--password`
save to the stash, alone or before `--web` starts; without a value they ask in the terminal
and fail where there is none, and an empty answer is the default or no password. Nothing is
for one run only. A password is required
beyond loopback: `--web` asks for one when there is none. On loopback it is optional: without a `password` file there is
no login, but only `localhost` and loopback addresses are answered and proxied
requests are refused.

## Web UI

Columns: folders, prompts, the prompt itself, history. Selecting replaces only
what is to the right, and the selection is in the URL. The prompts column is
headed by its folder's path and ⋮ menu, the prompt by its name ("Prompt: …").
The sidebar button, always in the top left corner, shows and hides the folders (kept per
browser); dragging a prompt onto it shows them until the drop. "Queue" (the running image
and the slopglass, an hourglass of slime that sticks before it flows, counting down the images still to make, while it works; a click on the image opens its prompt or chat, on the slopglass the queue) and "Flagged" (a flag and their number, only while there
are some) stand above Chats and Settings in the folder column; the ads stand right above them.
They open a page beside the folders, in place of all to their right (`?flagged`, `?queue`, `?chats`).

- The picture of a prompt in the list has a band while its images are in the queue: how many
  wait, and a spinner on the one being made. With new images it opens at the oldest new one, as reruns of an
  older revision are not the newest images.
- After a click (or Tab) on an item of the folders, the prompts or the list of Settings, arrow
  up and down go through that column and left and right do nothing; after any other click,
  also elsewhere in those columns, left and right go through the images and up and down
  to the image at the same place in the newer or older revision. An item opens
  when the keys rest on it, so that the new images of those passed stay new.
- A heading opens its thing, icons at its right act on it ("History ⤢", ▶).
- Settings (`?settings=` in the URL) takes the place of the prompts and of all to the right:
  a list (LLM API endpoint, My AI requests, General settings, the configured image models, About)
  and the page of the chosen one. Dialogs are for short questions. The first has the
  address of mlx-serve, all its image models under full names, to use them from there, and
  the chat model; "Diagnostics…" beside Connect shows its answer to `/v1/models` as it came,
  the JSON indented, from the saved address with its key. A page never waits for the server: it shows the last answer, and where
  that is old asks from the browser, with a spinner, which replaces only the parts that
  depend on it. A name is asked only when a model is in use already; then its page
  opens. Save shows once something is changed, and leaving asks. The folder one came from
  opens with the prompt that was open in it.
- "+ Edit image" opens a page that asks for the image: a file, or one of the 24 images and
  archive items looked at last (`viewed_at`, not part of `Stamp`). The brush beside an image skips it: a new edit with that image, last in the folder.
  Deleting an edit goes back to the image of the stash it was made from, if that is still there.
  The page says in red that real people must have given their permission: keep it visible.
  It stands there alone for 4 seconds before the upload area comes, so that people stop to think.
  "Edit this one next" under a result goes on from there; a brush marks that image in
  the history, and edits among the prompts.
- Search: a field under "Sloppator" at the top of the folder column, outside the refreshed
  region and `hx-preserve`d, as it is typed into while the page is replaced. It asks for the whole
  page after a pause; the results are a page beside the folders (`?search=`, `webui/search.go`,
  `store/search.go`): prompts by the text or note (what Ask AI was asked) of any revision, or the title, one row each with the
  best revision's snippet and the other matching ones folded under it (newest first; kept open
  over refreshes in `app.js`), then folders, collections, archives and archive items by name, and chats by their messages and title (a click opens the message, `#m<id>`). All words must be
  there, the last also as a prefix, `"…"` a phrase; every term is quoted, so nothing typed is FTS5
  syntax. A click opens the newest image of that revision, or its text. The first search of a
  row is a new history entry, the next replace it. An image or archive file name (its uuid) goes
  there. `/` goes to the field, Esc goes back, arrows go into and through the results.
- "+ Add folder" and "+ Add image prompt" stand under their lists. What belongs to the
  whole stash (Settings, log out) is at the bottom of the folder column:
  visible, not in a menu. A folder inside a folder is added in its row's ⋮ menu.
- `--web` gives a new stash the folder "Experiments" (`store/example.go`): a
  prompt to generate, one with contradictions for the AI to fix, and an empty one
  for it to write. `/` opens the first prompt while the stash has no images, so a
  new user's first click can be Generate. Deleted, they stay deleted.
- A click on the picture on the stage, or a double click on an image in the history,
  lays the stage over everything but the history, until a click on it, Esc or another
  double click on the same image. Space does both, outside text fields. Dragged down
  or up, the picture gets bigger or smaller, as with the divider. The white beside it
  does nothing. ↗ beside it opens it in a new window: as the click did that, it was
  easy to close both windows by accident.
- Other adding and rare actions live in ⋮ menus, not in headings. A menu is the
  `<template>` inside its button, shown in the shared `#menu` popover, so that a
  refresh of the column does not close it. A click that closes a menu does
  nothing else.
- Bulk picking exists only in the whole-page history, never on the main page. Picks
  are numbered in the order of the clicks (a Shift+click range: oldest first), which
  is the order a collection gets them in.
- A collection takes the place of the prompt and the history: a page of numbered
  tiles to drag into order. A click, Space or Enter reads from that image in the
  slideshow, Esc comes back. "Add to collection" starts at the one changed last, so
  that Enter is enough. "Add images…" on its page splits it:
  the images of one prompt, chosen from a tree, come to the right (`from` in the URL), to be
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
  can still be made small; a big × at its top right hides it. Below it a line of what it was
  made from, each part a link.
- Buttons say what they do ("Delete prompt", "Save changes") and hide when they
  have nothing to do.
- The notice of a delete (`#toast`, `hx-preserve`d, so it stays over page changes) shows
  thumbnails of what its Undo brings back, from where they are parked (`/undo/<token>/<n>`).
  Deletes while it shows join it: one Undo for all, 15 seconds from the latest. Its × makes
  them final at once, files too.
- "Show changes" compares the editor with the current version, whitespace
  always marked: there is no mode to hide a changed line break.
- While the queue works, sloppator advertises itself over the queue, in the folder column: `static/slogans.txt`,
  a line each, two or three lines high in the narrow column. Silly is right here. General
  settings turns it off (`hide_ads`); × only until tomorrow, in that browser. Shown in
  random order; the file is in the order they were written.
- Colours are the tokens at the top of `app.css`: swamp greens, an AI answer on
  blue (`--ai`) so that it does not pass for the editor, nearly neutral
  around images, text contrast at least 4.5:1 in light and dark.
- No spelling or grammar checks anywhere: `spellcheck` and `writingsuggestions` are off on `<html>`,
  and `app.js` marks every field against extensions (Grammarly), as they send the text away. Ask AI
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
  in a CSS variable or in `app.js`, and is put back after the swap. Do not put a
  button into a region that an autosave swaps: it can vanish under a click.
- Browsers read response headers as Latin-1: text in `HX-Trigger` goes through
  `headerJSON`.
- New `<img>` elements are blank until decoded, which flickers. `app.js` puts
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
  Turbo models run without guidance, so there is no field for it.
- Edits (2026-12-20, also FLUX.2 klein and full Qwen-Image 2.1 can; Krea cannot): what is
  not asked for stays practically the same. Swapping or removing a thing works at
  once. An extra arm went alone with one seed of three, the others took its neighbour too:
  say exactly which one, and try a few seeds. 16 s at 768x768, 92 s at 2048x1536. There is no
  mask, mlx-serve refuses one.
- Upscaling at strength 0.5 is sharper than 0.3 and keeps the composition.

## Plan

Data model, web shell, browsing and editing, queue and generation, AI and
collections, search, chats and a new look of the middle panel are done. Next:

1. Edits: more reference images ("the hat from image 2"), making a finished edit
   bigger.

Waiting: collections: captions, two pages at once, dragging images from the history onto a
collection; not now.
