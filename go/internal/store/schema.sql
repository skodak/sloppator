-- sloppator schema (SQLite). Embedded by store.go and run on a new database.
--
-- Conventions: ids are AUTOINCREMENT, so that the number of a deleted thing is never
-- given to another one: files, links and jobs name things by it. A column with JSON in it
-- that SQL does not look into has a name ending in json; timestamps are RFC 3339 UTC TEXT;
-- booleans are INTEGER 0/1; JSON is TEXT checked with json_valid().
-- Columns with one of a few words have no CHECK where new words may come, as changing it
-- means to rebuild the table: --doctor knows the words (doctor.go) and reports others.
-- PRAGMA foreign_keys = ON. Deleting a folder or prompt cascades in the
-- database; the app removes the image files first (it lists them, deletes
-- the rows in one transaction, then unlinks the files).

-- Folders: nested, ordered by hand.
CREATE TABLE folders (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    parent_id   INTEGER REFERENCES folders(id) ON DELETE CASCADE,  -- NULL = top level
    position    INTEGER NOT NULL,           -- order among siblings, renumbered on move
    name        TEXT    NOT NULL            -- any text but '/', see ValidName
                CHECK (length(name) BETWEEN 1 AND 64),
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);
CREATE INDEX folders_parent ON folders(parent_id, position);
-- Unique among siblings, ignoring case, so a path names exactly one folder.
CREATE UNIQUE INDEX folders_name ON folders(ifnull(parent_id, 0), name COLLATE NOCASE);
-- The model presets (names in config.json) for all in a folder, one for each kind of
-- result; no row = inherited.
CREATE TABLE folder_presets (
    folder_id   INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    media       TEXT    NOT NULL,           -- as prompts.media
    preset_name TEXT    NOT NULL,
    PRIMARY KEY (folder_id, media)
) WITHOUT ROWID;

-- What is made: "media" is 'image', 'video' or 'audio' in all tables that have it. Only
-- images and videos are made for now.

-- Prompts: ordered items in a folder.
CREATE TABLE prompts (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    folder_id   INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    title       TEXT    NOT NULL DEFAULT '',  -- '' = show the first words of the text
    media       TEXT    NOT NULL DEFAULT 'image',  -- set when it is made, never changed
    preset_name TEXT,                       -- NULL = inherit from folders
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);
CREATE INDEX prompts_folder ON prompts(folder_id, position);

-- Parts: a clip of a film, a page of a manga. Every prompt has at least one. They are numbered by their
-- place, so only the id says which one it is.
CREATE TABLE prompt_parts (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,           -- 0, 1, … without gaps
    name        TEXT    NOT NULL DEFAULT '',
    draft_text  TEXT,                       -- unsaved editor text; NULL = same as latest revision
    usesjson    TEXT    NOT NULL DEFAULT '{}',  -- the marks: what the next results do with the sources, by their places (sources.slot): {"12": store.Use}
    -- Pending AI proposal (at most one per part), shown as a diff against
    -- proposal_base until accepted (-> new revision) or discarded (-> NULLs).
    proposal_text    TEXT,
    proposal_request TEXT,                  -- JSON: task, request, base text (store.ProposalMeta)
    proposal_base    INTEGER REFERENCES prompt_revisions(id) ON DELETE SET NULL,
    updated_at  TEXT    NOT NULL            -- the one worked on last is shown first
);
CREATE INDEX prompt_parts_prompt ON prompt_parts(prompt_id, position);

-- Revisions: immutable. The current revision of a part is the highest number. Save
-- and Accept append a new revision; nothing is ever rewritten.
CREATE TABLE prompt_revisions (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    part_id     INTEGER NOT NULL REFERENCES prompt_parts(id) ON DELETE CASCADE,  -- one of that prompt
    number      INTEGER NOT NULL,           -- rev1, rev2, … per part
    text        TEXT    NOT NULL,           -- exactly as typed; of music the style, then the lyrics (gen.SplitSong)
    source      TEXT    NOT NULL,           -- edit | ai | describe | copy
    note        TEXT    NOT NULL DEFAULT '',-- what the AI was asked, …
    created_at  TEXT    NOT NULL,
    usesjson    TEXT,                       -- its selection of the source media (store.Selected), NULL = not known. Follows when one is replaced while it is current
    UNIQUE (part_id, number)
);
CREATE INDEX prompt_revisions_prompt ON prompt_revisions(prompt_id);

-- Drips: what the models made, images and videos, later also sounds (media). Each
-- belongs to one prompt and to the revision it was made from.
-- uuid (UUIDv7, time-ordered) names the file and is the drip's public
-- identity: paste a file name into search to find where it came from.
CREATE TABLE drips (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    uuid              TEXT    NOT NULL UNIQUE,  -- UUIDv7, lowercase canonical form
    prompt_id         INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    prompt_revision_id INTEGER NOT NULL REFERENCES prompt_revisions(id) ON DELETE CASCADE,
    job_id            INTEGER REFERENCES jobs(id) ON DELETE SET NULL,
    -- How it was made: 'generate' sends the revision's text;
    -- 'regenerate' ("Generate image") sends the source drip's stored request again, with
    -- the changes in the job; 'redraw' is image-to-image from
    -- the source drip's PNG. 'edit' changes a picture of sources (in old ones a drip) as the
    -- revision's text says.
    origin            TEXT    NOT NULL DEFAULT 'generate',
    source_drip_id   INTEGER REFERENCES drips(id) ON DELETE SET NULL,
    created_at        TEXT    NOT NULL,
    file              TEXT    NOT NULL,     -- prompts/<prompt_id>/<uuid>.png or .mp4; beside it <uuid>.thumb.jpg, and the still of a video, <uuid>.png
    media             TEXT    NOT NULL DEFAULT 'image',
    length_ms         INTEGER NOT NULL DEFAULT 0,      -- how long it plays
    settingsjson      TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(settingsjson)),  -- what only some kinds have: frame rate, voice…
    -- What was actually sent (resolved, so editing config.json never
    -- rewrites history):
    preset_name       TEXT    NOT NULL,
    endpoint          TEXT    NOT NULL,
    model             TEXT    NOT NULL,
    prompt            TEXT    NOT NULL,     -- the prompt text
    negative_prompt   TEXT    NOT NULL DEFAULT '',
    size              TEXT    NOT NULL,     -- requested WxH
    seed              INTEGER NOT NULL,
    steps             INTEGER NOT NULL DEFAULT 0,      -- 0 = model default
    guidance_scale    REAL,
    loras             TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(loras)),  -- [{"path","scale"}]
    -- The exact JSON body sent to mlx-serve (minus stream and
    -- preview; a picture in it is stored as {"source_id": N} or {"drip_id": N}, which in
    -- old ones is a source too: those were drips, and kept their ids):
    -- the source of truth for making it again. The columns above repeat
    -- parts of it for search and display.
    request           TEXT    NOT NULL CHECK (json_valid(request)),
    duration_ms       INTEGER NOT NULL DEFAULT 0,      -- how long it took to make
    favorite          INTEGER NOT NULL DEFAULT 0,  -- starred: the prompt's tile, at most one per part
    seen              INTEGER NOT NULL DEFAULT 0,
    viewed_at         TEXT,                 -- when it was last shown on the stage
    lineagejson       TEXT    NOT NULL DEFAULT '{}', -- what it was made from, and that in turn, only ids, uuids and numbers (origins.go): stays when that is deleted
    source_id         INTEGER REFERENCES sources(id) ON DELETE SET NULL  -- the first of the sources it was made from
);
CREATE INDEX drips_prompt  ON drips(prompt_id, id);
CREATE INDEX drips_revision ON drips(prompt_revision_id);
CREATE INDEX drips_unseen  ON drips(prompt_id) WHERE seen = 0;

-- Source media: what the results of a prompt are made from. Files of their own, in the user's
-- order, which gives them the names some models know them by (<Picture 1>). Their ids and those
-- of the drips are never the same in an old stash, see drips.request.
CREATE TABLE sources (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    media       TEXT    NOT NULL,           -- 'image' for an empty place, until it is filled
    uuid        TEXT    UNIQUE,             -- NULL = an empty place
    file        TEXT    NOT NULL DEFAULT '',  -- sources/<prompt_id>/<uuid>, with the endings of drips.file
    name        TEXT    NOT NULL DEFAULT '',  -- by itself: the uploaded file's name, or of a copy its prompt and revision
    width       INTEGER NOT NULL DEFAULT 0,
    height      INTEGER NOT NULL DEFAULT 0,
    length_ms   INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT    NOT NULL,
    lineagejson TEXT    NOT NULL DEFAULT '{}',  -- as that of drips
    settingsjson TEXT   NOT NULL DEFAULT '{}',  -- as that of drips: frames of a video
    label       TEXT    NOT NULL DEFAULT '',    -- what the user calls it, "" = name
    slot        INTEGER NOT NULL DEFAULT 0,     -- its place, which stays when another one replaces it: the id of the first one there
    frame       INTEGER NOT NULL DEFAULT 0      -- of a video: the one chosen last in any part, which its thumbnail shows
);
CREATE INDEX sources_prompt ON sources(prompt_id, position);

-- Flagged images, in an order of the user's: the Flagged page, to act on all at once.
CREATE TABLE flags (
    drip_id INTEGER PRIMARY KEY REFERENCES drips(id) ON DELETE CASCADE,
    position INTEGER NOT NULL               -- gaps are fine
);
CREATE INDEX flags_order ON flags(position);

-- Collections: images of any prompts in reading order, to tell a story. Items
-- of a folder beside its prompts. An image is in one at most once.
CREATE TABLE collections (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    folder_id   INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,           -- one row of positions with the folder's prompts
    title       TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL            -- also set when its images change
);
CREATE INDEX collections_folder ON collections(folder_id, position);
CREATE TABLE collection_drips (
    collection_id INTEGER NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    drip_id      INTEGER NOT NULL REFERENCES drips(id) ON DELETE CASCADE,
    position      INTEGER NOT NULL,         -- reading order; gaps are fine
    cover         INTEGER NOT NULL DEFAULT 0,  -- the front page, at most one; none = the first image
    PRIMARY KEY (collection_id, drip_id)
) WITHOUT ROWID;
CREATE INDEX collection_drips_drip ON collection_drips(drip_id);

-- Archives: photos of the user's and copies of images and videos, owned (unlike a collection,
-- which links): a safety copy against deleting a prompt by accident, and material
-- to start edits from. Items of a folder beside its prompts.
CREATE TABLE archives (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    folder_id   INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,           -- one row of positions with the folder's prompts
    title       TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL            -- also set when its files change
);
CREATE INDEX archives_folder ON archives(folder_id, position);
CREATE TABLE archive_files (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    archive_id      INTEGER NOT NULL REFERENCES archives(id) ON DELETE CASCADE,
    position        INTEGER NOT NULL,       -- the user's order; gaps are fine
    uuid            TEXT    NOT NULL UNIQUE,  -- UUIDv7: archives/<archive_id>/<uuid>, with the endings of drips.file
    file            TEXT    NOT NULL,       -- relative to the stash
    name            TEXT    NOT NULL DEFAULT '',  -- a label, which the user may change: the uploaded file's name, or of a copy its prompt and revision
    media           TEXT    NOT NULL DEFAULT 'image',
    length_ms       INTEGER NOT NULL DEFAULT 0,  -- how long it plays
    width           INTEGER NOT NULL,       -- 0 of a sound
    height          INTEGER NOT NULL,
    source_drip_id INTEGER REFERENCES drips(id) ON DELETE SET NULL,  -- copied from; a label only
    created_at      TEXT    NOT NULL,
    viewed_at       TEXT,                   -- looked at last: the "Last viewed" of new edits
    settingsjson    TEXT    NOT NULL DEFAULT '{}', -- what only some kinds have; nothing yet
    lineagejson     TEXT    NOT NULL DEFAULT '{}', -- as that of drips; of a stitched video its two parts, their cuts and lineages
    favorite        INTEGER NOT NULL DEFAULT 0  -- starred: the archive's tile, at most one; none = the first item
);
CREATE INDEX archive_files_order ON archive_files(archive_id, position);
CREATE INDEX archive_files_viewed ON archive_files(viewed_at);

-- Jobs: the one queue in front of mlx-serve. One image or video job = one seed.
CREATE TABLE jobs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    group_id    INTEGER NOT NULL,           -- first job's id of one click on Generate
    lane        TEXT    NOT NULL            -- what it is and where it queues, run in this order:
                CHECK (lane IN ('chat','priority','background')),  -- chat = AI job; priority/background = image or video job
    state       TEXT    NOT NULL DEFAULT 'queued'
                CHECK (state IN ('queued','running','done','failed','cancelled')),
    position    REAL    NOT NULL,           -- order within the lane; REAL so a move is one UPDATE
    prompt_id   INTEGER REFERENCES prompts(id) ON DELETE CASCADE,
    params      TEXT    NOT NULL CHECK (json_valid(params)),
    -- priority/background: gen.Spec; chat: ai.Spec (of a chat, no prompt_id)
    error       TEXT,
    attempts    INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT    NOT NULL,
    started_at  TEXT,
    finished_at TEXT
);
CREATE INDEX jobs_queue ON jobs(lane, position) WHERE state = 'queued';

-- Questions to the AI about prompts, with their answers: the "Asked" list of the page
-- "My AI requests". They outlive the prompt, without the texts.
CREATE TABLE asks (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    prompt_id   INTEGER REFERENCES prompts(id) ON DELETE SET NULL,
    kind        TEXT    NOT NULL,           -- of the prompt
    media       TEXT    NOT NULL DEFAULT 'image',
    task        TEXT    NOT NULL,           -- write | improve | describe
    request     TEXT    NOT NULL,           -- '' = describe
    base_text   TEXT    NOT NULL,           -- the text it was asked about
    answer      TEXT    NOT NULL,
    error       TEXT    NOT NULL DEFAULT '',
    drip_id    INTEGER REFERENCES drips(id) ON DELETE SET NULL,  -- the image it looked at
    model       TEXT    NOT NULL,           -- the chat model
    outcome     TEXT    NOT NULL,           -- waiting | accepted | discarded | retried | own | failed (asks.go)
    revision_id  INTEGER REFERENCES prompt_revisions(id) ON DELETE SET NULL,  -- made by Accept
    asked_at    TEXT    NOT NULL,
    answered_at TEXT    NOT NULL
);
CREATE INDEX asks_request ON asks(kind, request);
CREATE INDEX asks_prompt ON asks(prompt_id);
CREATE TRIGGER asks_prompt_gone BEFORE DELETE ON prompts BEGIN
    UPDATE asks SET base_text = '', answer = '' WHERE prompt_id = OLD.id;
END;

-- Chats with the chat model, not about images. Their jobs (lane chat) hold only the
-- chat's id: {"task":"chat","chat_id"}; the answer becomes a message.
CREATE TABLE chats (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    title       TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL,          -- the last message: the list is newest first
    personality TEXT    NOT NULL DEFAULT '', -- who answers: an id (ai.Mate), in old ones a name; '' = the default
    pinned      INTEGER NOT NULL DEFAULT 0  -- 1: at the top of the list
);
CREATE TABLE chat_messages (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    chat_id     INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    role        TEXT    NOT NULL CHECK (role IN ('user','assistant')),
    text        TEXT    NOT NULL,
    created_at  TEXT    NOT NULL,
    model       TEXT    NOT NULL DEFAULT '' -- of an answer: the id of the model that wrote it, '' = not known, or made here
);
CREATE INDEX chat_messages_chat ON chat_messages(chat_id, id);
-- Prompts shown under a code block of a message: made from it ("New prompt from this"), or
-- the one a chat is about ("Let's discuss this").
CREATE TABLE chat_prompts (
    message_id  INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
    block       INTEGER NOT NULL,           -- which code block of the message, from 0
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    PRIMARY KEY (message_id, block, prompt_id)
) WITHOUT ROWID;
CREATE INDEX chat_prompts_prompt ON chat_prompts(prompt_id);

-- Login sessions (the password hash lives in ~/.sloppator/password).
CREATE TABLE sessions (
    token_hash  BLOB    PRIMARY KEY,        -- sha256 of the cookie value
    created_at  TEXT    NOT NULL,
    expires_at  TEXT    NOT NULL
) WITHOUT ROWID;

-- Full-text search: text and note of every revision, titles, names, chat messages.
-- Maintained by the app: revisions are immutable, so they are only ever inserted;
-- titles and names are replaced on rename. An image uuid is looked up
-- directly in drips.uuid, not here.
CREATE VIRTUAL TABLE search USING fts5(
    kind   UNINDEXED,   -- 'revision' | 'note' (of a revision) | 'drip' | 'title' | 'folder' | 'collection' | 'archive' | 'archivefile' (its name) | 'source' (its label and name) | 'chat' (a message) | 'chattitle'
    ref_id UNINDEXED,   -- id in that table
    text,
    tokenize = 'unicode61 remove_diacritics 2'
);
