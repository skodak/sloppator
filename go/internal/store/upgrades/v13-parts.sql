-- Version 12 to 13: a prompt has parts, each with its own text, revisions and marks. What there is becomes the one part of each, with
-- the id of the prompt.
CREATE TABLE prompt_parts (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    name        TEXT    NOT NULL DEFAULT '',
    draft_text  TEXT,
    usesjson    TEXT    NOT NULL DEFAULT '{}',
    proposal_text    TEXT,
    proposal_request TEXT,
    proposal_base    INTEGER REFERENCES prompt_revisions(id) ON DELETE SET NULL,
    updated_at  TEXT    NOT NULL
);
CREATE INDEX prompt_parts_prompt ON prompt_parts(prompt_id, position);
INSERT INTO prompt_parts (id, prompt_id, position, draft_text, usesjson, proposal_text, proposal_request, proposal_base, updated_at)
    SELECT id, id, 0, draft_text, (SELECT json_group_object(x.slot, json(x.usejson)) FROM sources x WHERE x.prompt_id = p.id),
        proposal_text, proposal_request, proposal_base, updated_at FROM prompts p;
ALTER TABLE prompts DROP COLUMN draft_text;
ALTER TABLE prompts DROP COLUMN proposal_text;
ALTER TABLE prompts DROP COLUMN proposal_request;
ALTER TABLE prompts DROP COLUMN proposal_base;

ALTER TABLE sources ADD COLUMN frame INTEGER NOT NULL DEFAULT 0;
UPDATE sources SET frame = ifnull(json_extract(usejson, '$.frame'), 0);
ALTER TABLE sources DROP COLUMN usejson;

-- The numbers count in each part, so the table is made anew.
CREATE TABLE new_revisions (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    part_id     INTEGER NOT NULL REFERENCES prompt_parts(id) ON DELETE CASCADE,
    number      INTEGER NOT NULL,
    text        TEXT    NOT NULL,
    source      TEXT    NOT NULL,
    note        TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL,
    usesjson    TEXT,
    UNIQUE (part_id, number)
);
INSERT INTO new_revisions (id, prompt_id, part_id, number, text, source, note, created_at, usesjson)
    SELECT id, prompt_id, prompt_id, number, text, source, note, created_at, usesjson FROM prompt_revisions;
INSERT INTO sqlite_sequence (name, seq) SELECT 'new_revisions', 0 WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'new_revisions');
UPDATE sqlite_sequence SET seq = ifnull((SELECT seq FROM sqlite_sequence WHERE name = 'prompt_revisions'), 0) WHERE name = 'new_revisions';
DROP TABLE prompt_revisions;
ALTER TABLE new_revisions RENAME TO prompt_revisions;
CREATE INDEX prompt_revisions_prompt ON prompt_revisions(prompt_id);
