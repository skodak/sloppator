-- sloppator schema (SQLite). Embedded by store.go and run on a new database.
--
-- Conventions: INTEGER PRIMARY KEY ids; timestamps are RFC 3339 UTC TEXT;
-- booleans are INTEGER 0/1; JSON is TEXT checked with json_valid().
-- PRAGMA foreign_keys = ON. Deleting a folder or prompt cascades in the
-- database; the app removes the image files first (it lists them, deletes
-- the rows in one transaction, then unlinks the files).

-- Folders: nested, ordered by hand. A top-level folder is a "project".
CREATE TABLE folders (
    id          INTEGER PRIMARY KEY,
    parent_id   INTEGER REFERENCES folders(id) ON DELETE CASCADE,  -- NULL = top level
    position    INTEGER NOT NULL,           -- order among siblings, renumbered on move
    name        TEXT    NOT NULL            -- path segment: [a-zA-Z0-9][a-zA-Z0-9_-]*, max 64
                CHECK (length(name) BETWEEN 1 AND 64 AND name NOT GLOB '*[^a-zA-Z0-9_-]*'
                       AND substr(name, 1, 1) GLOB '[a-zA-Z0-9]'),
    config_name TEXT,                       -- config.json preset; NULL = inherit
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);
CREATE INDEX folders_parent ON folders(parent_id, position);
-- Unique among siblings, ignoring case, so a path names exactly one folder.
CREATE UNIQUE INDEX folders_name ON folders(ifnull(parent_id, 0), name COLLATE NOCASE);

-- Prompts: ordered items in a folder. "The prompt is the image."
CREATE TABLE prompts (
    id          INTEGER PRIMARY KEY,
    folder_id   INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    title       TEXT    NOT NULL DEFAULT '',  -- '' = show the first words of the text
    draft_text  TEXT,                       -- unsaved editor text; NULL = same as latest version
    config_name TEXT,                       -- NULL = inherit from folders
    needs_work  INTEGER NOT NULL DEFAULT 0,
    -- Pending AI proposal (at most one per prompt), shown as a diff against
    -- proposal_base until accepted (-> new version) or discarded (-> NULLs).
    proposal_text    TEXT,
    proposal_request TEXT,                  -- JSON: task, request, base text (store.ProposalMeta)
    proposal_base    INTEGER REFERENCES prompt_versions(id) ON DELETE SET NULL,
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);
CREATE INDEX prompts_folder ON prompts(folder_id, position);

-- Versions: immutable. The current version is the highest number. Save
-- and Accept append a new version; nothing is ever rewritten.
CREATE TABLE prompt_versions (
    id          INTEGER PRIMARY KEY,
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    number      INTEGER NOT NULL,           -- v1, v2, … per prompt
    text        TEXT    NOT NULL,           -- Mustache template text
    source      TEXT    NOT NULL CHECK (source IN ('edit','ai','describe','restore','cli','copy')),
    note        TEXT    NOT NULL DEFAULT '',-- AI request, "restored v3", …
    created_at  TEXT    NOT NULL,
    UNIQUE (prompt_id, number)
);

-- Images: always belong to one prompt and the version they were made from.
-- uuid (UUIDv7, time-ordered) names the file and is the image's public
-- identity: paste a file name into search to find where it came from.
CREATE TABLE images (
    id                INTEGER PRIMARY KEY,
    uuid              TEXT    NOT NULL UNIQUE,  -- UUIDv7, lowercase canonical form
    prompt_id         INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    prompt_version_id INTEGER NOT NULL REFERENCES prompt_versions(id) ON DELETE CASCADE,
    job_id            INTEGER REFERENCES jobs(id) ON DELETE SET NULL,
    -- How it was made: 'generate' renders the version's template now;
    -- 'replay' resends source_image's stored request (optionally another
    -- seed); 'upscale' is image-to-image from source_image's PNG (variation,
    -- strength ~0.5) at a bigger size. Both ignore today's template,
    -- snippets, values and config.json.
    origin            TEXT    NOT NULL DEFAULT 'generate' CHECK (origin IN ('generate','replay','upscale')),
    source_image_id   INTEGER REFERENCES images(id) ON DELETE SET NULL,
    created_at        TEXT    NOT NULL,
    file              TEXT    NOT NULL,     -- images/YYYYMMDD/<uuid>.png; thumb = <uuid>.thumb.jpg beside it
    -- What was actually sent (resolved, so editing config.json or a snippet
    -- never rewrites history):
    config_name       TEXT    NOT NULL,
    endpoint          TEXT    NOT NULL,
    model             TEXT    NOT NULL,
    prompt            TEXT    NOT NULL,     -- rendered prompt text
    negative_prompt   TEXT    NOT NULL DEFAULT '',
    size              TEXT    NOT NULL,     -- requested WxH
    seed              INTEGER NOT NULL,
    steps             INTEGER NOT NULL DEFAULT 0,      -- 0 = model default
    guidance_scale    REAL,
    loras             TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(loras)),  -- [{"path","scale"}]
    template_values   TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(template_values)), -- values used, after bubbling
    -- The exact JSON body sent to /v1/images/generations (minus stream and
    -- preview; an upscale's base64 "image" is stored as {"image_id": N}):
    -- the source of truth for replay. The columns above repeat
    -- parts of it for search and display.
    request           TEXT    NOT NULL CHECK (json_valid(request)),
    duration_ms       INTEGER NOT NULL DEFAULT 0,
    favorite          INTEGER NOT NULL DEFAULT 0,  -- starred: the prompt's tile, at most one per prompt
    seen              INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX images_prompt  ON images(prompt_id, id);
CREATE INDEX images_version ON images(prompt_version_id);
CREATE INDEX images_unseen  ON images(prompt_id) WHERE seen = 0;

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

-- Snippets: Mustache partials ({{> hero}}), global, versioned like prompts.
CREATE TABLE snippets (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE COLLATE NOCASE  -- partial name: folder-name segments joined by '/',
                CHECK (length(name) BETWEEN 1 AND 128   -- e.g. 'hero', 'places/roof'
                       AND name NOT GLOB '*[^a-zA-Z0-9_/-]*'
                       AND substr(name, 1, 1) GLOB '[a-zA-Z0-9]'
                       AND name NOT GLOB '*/' AND name NOT GLOB '*//*' AND name NOT GLOB '*/[^a-zA-Z0-9]*'),
    created_at  TEXT    NOT NULL
);
CREATE TABLE snippet_versions (
    id          INTEGER PRIMARY KEY,
    snippet_id  INTEGER NOT NULL REFERENCES snippets(id) ON DELETE CASCADE,
    number      INTEGER NOT NULL,
    text        TEXT    NOT NULL,
    source      TEXT    NOT NULL CHECK (source IN ('edit','ai','restore')),
    note        TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    UNIQUE (snippet_id, number)
);
-- Which snippet versions an image was rendered with.
CREATE TABLE image_snippets (
    image_id            INTEGER NOT NULL REFERENCES images(id) ON DELETE CASCADE,
    snippet_version_id  INTEGER NOT NULL REFERENCES snippet_versions(id) ON DELETE RESTRICT,
    PRIMARY KEY (image_id, snippet_version_id)
) WITHOUT ROWID;

-- Template values ({{outfit}}): on a prompt, a folder, or global (both NULL).
-- Lookup bubbles prompt -> folder -> parent folders -> global; nearest wins.
-- Text only; '' is false for {{#section}}.
CREATE TABLE template_values (
    id          INTEGER PRIMARY KEY,
    folder_id   INTEGER REFERENCES folders(id) ON DELETE CASCADE,
    prompt_id   INTEGER REFERENCES prompts(id) ON DELETE CASCADE,
    name        TEXT    NOT NULL            -- [a-zA-Z][a-zA-Z0-9_]*
                CHECK (length(name) BETWEEN 1 AND 64 AND name NOT GLOB '*[^a-zA-Z0-9_]*'
                       AND substr(name, 1, 1) GLOB '[a-zA-Z]'),
    value       TEXT    NOT NULL,
    CHECK (folder_id IS NULL OR prompt_id IS NULL)
);
CREATE UNIQUE INDEX template_values_owner
    ON template_values(ifnull(folder_id, 0), ifnull(prompt_id, 0), name);

-- Jobs: the one queue in front of mlx-serve. One image job = one seed.
CREATE TABLE jobs (
    id          INTEGER PRIMARY KEY,
    group_id    INTEGER NOT NULL,           -- first job's id of one Generate/batch click
    lane        TEXT    NOT NULL            -- what it is and where it queues, run in this order:
                CHECK (lane IN ('chat','priority','background')),  -- chat = AI job; priority/background = image job
    state       TEXT    NOT NULL DEFAULT 'queued'
                CHECK (state IN ('queued','running','done','failed','cancelled')),
    position    REAL    NOT NULL,           -- order within the lane; REAL so a move is one UPDATE
    prompt_id   INTEGER REFERENCES prompts(id) ON DELETE CASCADE,
    params      TEXT    NOT NULL CHECK (json_valid(params)),
    -- priority/background: {"version_id","config_name","size","seed"} (generate), or
    --        {"source_image_id","origin":"replay","seed"?} or
    --        {"source_image_id","origin":"upscale","size","strength"}
    -- chat:                {"task":"write|improve|describe","request","base_version_id","image_id"|"upload"}
    error       TEXT,
    attempts    INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT    NOT NULL,
    started_at  TEXT,
    finished_at TEXT
);
CREATE INDEX jobs_queue ON jobs(lane, position) WHERE state = 'queued';

-- Login sessions (the password hash lives in ~/.sloppator/password).
CREATE TABLE sessions (
    token_hash  BLOB    PRIMARY KEY,        -- sha256 of the cookie value
    created_at  TEXT    NOT NULL,
    expires_at  TEXT    NOT NULL
) WITHOUT ROWID;

-- Full-text search across everything (prompt text of every version,
-- rendered prompts, snippet texts, prompt titles, folder names). Maintained
-- by the app: versions are immutable, so they are only ever inserted;
-- titles and names are replaced on rename. An image uuid is looked up
-- directly in images.uuid, not here.
CREATE VIRTUAL TABLE search USING fts5(
    kind   UNINDEXED,   -- 'version' | 'image' | 'snippet' | 'title' | 'folder' | 'collection'
    ref_id UNINDEXED,   -- id in that table
    text,
    tokenize = 'unicode61 remove_diacritics 2'
);
