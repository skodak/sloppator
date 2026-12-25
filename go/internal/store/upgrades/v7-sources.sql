-- Version 6 to 7: the start images of edits and videos were drips of a revision 0, now they are
-- sources with files of their own. They keep their ids, as requests and lineages name them by
-- these; new sources get higher ones than any drip had. An edit could also go on from a result:
-- that is copied.
CREATE TABLE sources (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    media       TEXT    NOT NULL,
    uuid        TEXT    UNIQUE,
    file        TEXT    NOT NULL DEFAULT '',
    name        TEXT    NOT NULL DEFAULT '',
    width       INTEGER NOT NULL DEFAULT 0,
    height      INTEGER NOT NULL DEFAULT 0,
    length_ms   INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT    NOT NULL,
    usejson     TEXT    NOT NULL DEFAULT '{}',
    lineagejson TEXT    NOT NULL DEFAULT '{}'
);
CREATE INDEX sources_prompt ON sources(prompt_id, position);
ALTER TABLE drips ADD COLUMN source_id INTEGER REFERENCES sources(id) ON DELETE SET NULL;
INSERT INTO sqlite_sequence (name, seq) SELECT 'sources', seq FROM sqlite_sequence WHERE name = 'drips';

-- What each of them was made from, for those older than the lineage.
CREATE TEMP TABLE made AS SELECT i.id, json_object('drip', i.id, 'uuid', i.uuid, 'media', i.media, 'prompt', i.prompt_id,
        'revision', i.prompt_revision_id, 'rev', v.number, 'made', i.origin, 'seed', i.seed) AS origin,
        json_extract(i.lineagejson, '$.origin') AS origin_of
    FROM drips i JOIN prompt_revisions v ON v.id = i.prompt_revision_id
    WHERE i.id IN (SELECT source_drip_id FROM drips WHERE origin = 'start') OR i.id IN (SELECT base_drip_id FROM prompts);
UPDATE made SET origin = json_set(origin, '$.from', json(origin_of)) WHERE origin_of IS NOT NULL;

INSERT INTO sources (id, prompt_id, position, media, uuid, file, name, width, height, created_at, usejson, lineagejson)
    SELECT i.id, i.prompt_id, row_number() OVER (PARTITION BY i.prompt_id ORDER BY i.id) - 1, 'image', i.uuid,
        'sources/' || i.prompt_id || '/' || i.uuid || '.png',
        iif(i.id = (SELECT min(id) FROM drips f WHERE f.prompt_id = i.prompt_id AND f.origin = 'start'), v.note, ''),
        CAST(i.size AS INTEGER), CAST(substr(i.size, instr(i.size, 'x') + 1) AS INTEGER), i.created_at,
        CASE WHEN p.kind = 'edit' THEN json_object('first', json(iif(p.base_drip_id IS NULL, 'true', 'false')), 'last', json('false'))
            WHEN i.settingsjson = '{}' THEN '{"first":true,"last":false}'
            ELSE json_remove(i.settingsjson, '$.at') END,
        i.lineagejson
    FROM drips i JOIN prompts p ON p.id = i.prompt_id JOIN prompt_revisions v ON v.id = i.prompt_revision_id
    WHERE i.origin = 'start';
UPDATE sources SET lineagejson = json_set(lineagejson, '$.origin', json((SELECT m.origin FROM made m JOIN drips i ON i.source_drip_id = m.id WHERE i.id = sources.id)))
    WHERE json_extract(lineagejson, '$.origin') IS NULL
        AND id IN (SELECT i.id FROM drips i JOIN made m ON m.id = i.source_drip_id);
UPDATE sources SET lineagejson = json_set(lineagejson, '$.at', (SELECT json_extract(settingsjson, '$.at') FROM drips WHERE id = sources.id))
    WHERE (SELECT json_extract(settingsjson, '$.at') FROM drips WHERE id = sources.id) > 0;
INSERT INTO file_copies (src, dst, gone) SELECT i.file, s.file, 1 FROM sources s JOIN drips i ON i.id = s.id;

INSERT INTO sources (prompt_id, position, media, uuid, name, width, height, created_at, usejson, lineagejson)
    SELECT p.id, (SELECT count(*) FROM sources s WHERE s.prompt_id = p.id), 'image',
        substr(i.uuid, 1, 24) || lower(hex(randomblob(6))), trim(p.title || ' rev' || v.number),
        CAST(i.size AS INTEGER), CAST(substr(i.size, instr(i.size, 'x') + 1) AS INTEGER), i.created_at, '{"first":true,"last":false}',
        json_object('origin', json(m.origin))
    FROM prompts p JOIN drips i ON i.id = p.base_drip_id JOIN prompt_revisions v ON v.id = i.prompt_revision_id JOIN made m ON m.id = i.id
    WHERE p.kind = 'edit';
UPDATE sources SET file = 'sources/' || prompt_id || '/' || uuid || '.png' WHERE file = '';
INSERT INTO file_copies (src, dst, gone) SELECT i.file, s.file, 0 FROM sources s JOIN prompts p ON p.id = s.prompt_id
    JOIN drips i ON i.id = p.base_drip_id WHERE s.id NOT IN (SELECT id FROM drips WHERE origin = 'start');
DROP TABLE made;

UPDATE drips SET source_id = source_drip_id, source_drip_id = NULL
    WHERE source_drip_id IN (SELECT id FROM drips WHERE origin = 'start') AND origin <> 'start';
UPDATE jobs SET params = json_set(json_remove(params, '$.source_drip_id'), '$.source_id', json_extract(params, '$.source_drip_id'))
    WHERE json_extract(params, '$.source_drip_id') IN (SELECT id FROM sources);
UPDATE jobs SET params = json_set(json_remove(params, '$.last_drip_id'), '$.last_source_id', json_extract(params, '$.last_drip_id'))
    WHERE json_extract(params, '$.last_drip_id') IS NOT NULL;
UPDATE jobs SET params = json_set(json_remove(params, '$.picture_drip_ids'), '$.picture_source_ids', json(json_extract(params, '$.picture_drip_ids')))
    WHERE json_extract(params, '$.picture_drip_ids') IS NOT NULL;
UPDATE jobs SET params = json_set(json_remove(params, '$.drip_id'), '$.source_id', json_extract(params, '$.drip_id'))
    WHERE lane = 'chat' AND json_extract(params, '$.drip_id') IN (SELECT id FROM sources);

UPDATE archive_files SET source_drip_id = NULL WHERE source_drip_id IN (SELECT id FROM drips WHERE origin = 'start');
UPDATE asks SET drip_id = NULL WHERE drip_id IN (SELECT id FROM drips WHERE origin = 'start');
UPDATE asks SET revision_id = NULL WHERE revision_id IN (SELECT id FROM prompt_revisions WHERE number = 0);
UPDATE prompts SET proposal_base = NULL WHERE proposal_base IN (SELECT id FROM prompt_revisions WHERE number = 0);
DELETE FROM flags WHERE drip_id IN (SELECT id FROM drips WHERE origin = 'start');
DELETE FROM collection_drips WHERE drip_id IN (SELECT id FROM drips WHERE origin = 'start');
DELETE FROM search WHERE kind = 'drip' AND ref_id IN (SELECT id FROM drips WHERE origin = 'start');
DELETE FROM search WHERE kind = 'note' AND ref_id IN (SELECT id FROM prompt_revisions WHERE number = 0);
INSERT INTO search (kind, ref_id, text) SELECT 'source', id, name FROM sources WHERE name <> '';
DELETE FROM drips WHERE origin = 'start';
DELETE FROM prompt_revisions WHERE number = 0;
ALTER TABLE prompts DROP COLUMN base_drip_id;
