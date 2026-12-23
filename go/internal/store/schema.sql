-- sloppator schema (SQLite). Embedded by store.go and run on a new database.
--
-- Conventions: INTEGER PRIMARY KEY ids; timestamps are RFC 3339 UTC TEXT;
-- booleans are INTEGER 0/1; JSON is TEXT checked with json_valid().
-- PRAGMA foreign_keys = ON. Deleting a folder or prompt cascades in the
-- database; the app removes the image files first (it lists them, deletes
-- the rows in one transaction, then unlinks the files).

-- Folders: nested, ordered by hand.
CREATE TABLE folders (
    id          INTEGER PRIMARY KEY,
    parent_id   INTEGER REFERENCES folders(id) ON DELETE CASCADE,  -- NULL = top level
    position    INTEGER NOT NULL,           -- order among siblings, renumbered on move
    name        TEXT    NOT NULL            -- any text but '/', see ValidName
                CHECK (length(name) BETWEEN 1 AND 64),
    preset_name TEXT,                       -- config.json preset; NULL = inherit
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);
CREATE INDEX folders_parent ON folders(parent_id, position);
-- Unique among siblings, ignoring case, so a path names exactly one folder.
CREATE UNIQUE INDEX folders_name ON folders(ifnull(parent_id, 0), name COLLATE NOCASE);

-- Prompts: ordered items in a folder.
CREATE TABLE prompts (
    id          INTEGER PRIMARY KEY,
    folder_id   INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    title       TEXT    NOT NULL DEFAULT '',  -- '' = show the first words of the text
    draft_text  TEXT,                       -- unsaved editor text; NULL = same as latest revision
    preset_name TEXT,                       -- NULL = inherit from folders
    -- Pending AI proposal (at most one per prompt), shown as a diff against
    -- proposal_base until accepted (-> new revision) or discarded (-> NULLs).
    proposal_text    TEXT,
    proposal_request TEXT,                  -- JSON: task, request, base text (store.ProposalMeta)
    proposal_base    INTEGER REFERENCES prompt_revisions(id) ON DELETE SET NULL,
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL,
    -- 'generate' draws the text; 'edit' changes an image as the text says. Set when
    -- it is made, never changed.
    kind        TEXT    NOT NULL DEFAULT 'generate' CHECK (kind IN ('generate','edit')),
    -- An edit's next image to start from; NULL = its start image.
    base_image_id INTEGER REFERENCES images(id) ON DELETE SET NULL
);
CREATE INDEX prompts_folder ON prompts(folder_id, position);

-- Revisions: immutable. The current revision is the highest number. Save
-- and Accept append a new revision; nothing is ever rewritten.
CREATE TABLE prompt_revisions (
    id          INTEGER PRIMARY KEY,
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    number      INTEGER NOT NULL,           -- v1, v2, … per prompt; 0 = the start of an edit: no text, its start image
    text        TEXT    NOT NULL,           -- exactly as typed
    source      TEXT    NOT NULL CHECK (source IN ('edit','ai','describe','restore','cli','copy')),
    note        TEXT    NOT NULL DEFAULT '',-- AI request, "restored v3", …
    created_at  TEXT    NOT NULL,
    UNIQUE (prompt_id, number)
);

-- Images: always belong to one prompt and the revision they were made from.
-- uuid (UUIDv7, time-ordered) names the file and is the image's public
-- identity: paste a file name into search to find where it came from.
CREATE TABLE images (
    id                INTEGER PRIMARY KEY,
    uuid              TEXT    NOT NULL UNIQUE,  -- UUIDv7, lowercase canonical form
    prompt_id         INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    prompt_revision_id INTEGER NOT NULL REFERENCES prompt_revisions(id) ON DELETE CASCADE,
    job_id            INTEGER REFERENCES jobs(id) ON DELETE SET NULL,
    -- How it was made: 'generate' sends the revision's text;
    -- 'regenerate' ("Generate image") sends source_image's stored request again, with
    -- the changes in the job; 'redraw' is image-to-image from
    -- source_image's PNG. 'edit' changes source_image as the revision's text says; 'start'
    -- is the image an edit prompt began with, a copy of source_image or of a file.
    origin            TEXT    NOT NULL DEFAULT 'generate',  -- no CHECK: a new word needs no upgrade
    source_image_id   INTEGER REFERENCES images(id) ON DELETE SET NULL,
    created_at        TEXT    NOT NULL,
    file              TEXT    NOT NULL,     -- images/YYYYMMDD/<uuid>.png; thumb = <uuid>.thumb.jpg beside it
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
    -- The exact JSON body sent to /v1/images/generations (minus stream and
    -- preview; a base64 "image" is stored as {"image_id": N}):
    -- the source of truth for making it again. The columns above repeat
    -- parts of it for search and display.
    request           TEXT    NOT NULL CHECK (json_valid(request)),
    duration_ms       INTEGER NOT NULL DEFAULT 0,
    favorite          INTEGER NOT NULL DEFAULT 0,  -- starred: the prompt's tile, at most one per prompt
    seen              INTEGER NOT NULL DEFAULT 0,
    viewed_at         TEXT                  -- when it was last shown on the stage
);
CREATE INDEX images_prompt  ON images(prompt_id, id);
CREATE INDEX images_revision ON images(prompt_revision_id);
CREATE INDEX images_unseen  ON images(prompt_id) WHERE seen = 0;

-- Flagged images, in an order of the user's: the Flagged page, to act on all at once.
CREATE TABLE flags (
    image_id INTEGER PRIMARY KEY REFERENCES images(id) ON DELETE CASCADE,
    position INTEGER NOT NULL               -- gaps are fine
);
CREATE INDEX flags_order ON flags(position);

-- Collections: images of any prompts in reading order, to tell a story. Items
-- of a folder beside its prompts. An image is in one at most once.
CREATE TABLE collections (
    id          INTEGER PRIMARY KEY,
    folder_id   INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,           -- one row of positions with the folder's prompts
    title       TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL            -- also set when its images change
);
CREATE INDEX collections_folder ON collections(folder_id, position);
CREATE TABLE collection_images (
    collection_id INTEGER NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    image_id      INTEGER NOT NULL REFERENCES images(id) ON DELETE CASCADE,
    position      INTEGER NOT NULL,         -- reading order; gaps are fine
    cover         INTEGER NOT NULL DEFAULT 0,  -- the front page, at most one; none = the first image
    PRIMARY KEY (collection_id, image_id)
) WITHOUT ROWID;
CREATE INDEX collection_images_image ON collection_images(image_id);

-- Archives: photos of the user's and copies of images, owned (unlike a collection,
-- which links): a safety copy against deleting a prompt by accident, and material
-- to start edits from. Items of a folder beside its prompts.
CREATE TABLE archives (
    id          INTEGER PRIMARY KEY,
    folder_id   INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,           -- one row of positions with the folder's prompts
    title       TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL            -- also set when its files change
);
CREATE INDEX archives_folder ON archives(folder_id, position);
CREATE TABLE archive_files (
    id              INTEGER PRIMARY KEY,
    archive_id      INTEGER NOT NULL REFERENCES archives(id) ON DELETE CASCADE,
    position        INTEGER NOT NULL,       -- the user's order; gaps are fine
    uuid            TEXT    NOT NULL UNIQUE,  -- UUIDv7: archive/<archive_id>/<uuid>.png and .thumb.jpg
    file            TEXT    NOT NULL,       -- relative to the stash
    name            TEXT    NOT NULL DEFAULT '',  -- a label, which the user may change: the uploaded file's name, or of a copy its prompt and revision
    width           INTEGER NOT NULL,
    height          INTEGER NOT NULL,
    source_image_id INTEGER REFERENCES images(id) ON DELETE SET NULL,  -- copied from; a label only
    created_at      TEXT    NOT NULL,
    viewed_at       TEXT                    -- looked at last: the "Last viewed" of new edits
);
CREATE INDEX archive_files_order ON archive_files(archive_id, position);
CREATE INDEX archive_files_viewed ON archive_files(viewed_at);

-- Jobs: the one queue in front of mlx-serve. One image job = one seed.
CREATE TABLE jobs (
    id          INTEGER PRIMARY KEY,
    group_id    INTEGER NOT NULL,           -- first job's id of one click on Generate
    lane        TEXT    NOT NULL            -- what it is and where it queues, run in this order:
                CHECK (lane IN ('chat','priority','background')),  -- chat = AI job; priority/background = image job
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
    id          INTEGER PRIMARY KEY,
    prompt_id   INTEGER REFERENCES prompts(id) ON DELETE SET NULL,
    kind        TEXT    NOT NULL CHECK (kind IN ('generate','edit')),  -- of the prompt
    task        TEXT    NOT NULL,           -- write | improve | describe
    request     TEXT    NOT NULL,           -- '' = describe
    base_text   TEXT    NOT NULL,           -- the text it was asked about
    answer      TEXT    NOT NULL,
    error       TEXT    NOT NULL DEFAULT '',
    image_id    INTEGER REFERENCES images(id) ON DELETE SET NULL,  -- the image it looked at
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
    id          INTEGER PRIMARY KEY,
    title       TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL,          -- the last message: the list is newest first
    personality TEXT    NOT NULL DEFAULT '' -- how the model talks: a name (ai.Personalities), '' = the default
);
CREATE TABLE chat_messages (
    id          INTEGER PRIMARY KEY,
    chat_id     INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    role        TEXT    NOT NULL CHECK (role IN ('user','assistant')),
    text        TEXT    NOT NULL,
    created_at  TEXT    NOT NULL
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
-- directly in images.uuid, not here.
CREATE VIRTUAL TABLE search USING fts5(
    kind   UNINDEXED,   -- 'revision' | 'note' (of a revision) | 'image' | 'title' | 'folder' | 'collection' | 'archive' | 'archivefile' (its name) | 'chat' (a message) | 'chattitle'
    ref_id UNINDEXED,   -- id in that table
    text,
    tokenize = 'unicode61 remove_diacritics 2'
);
