-- Version 10 to 11: one set of marks for all models. A source is used as a picture, as a video, as a
-- sound, or not at all. So one that was used in two ways is there twice, the order says which picture
-- a video begins with, and an empty place before one that it only ends with says that it begins with
-- nothing. Originals keep their ids, as the waiting jobs name them.
ALTER TABLE sources ADD COLUMN label TEXT NOT NULL DEFAULT '';

-- Whether a model of the MiniMax kind followed all sources is only known from what was sent at last.
CREATE TEMP TABLE follows AS SELECT p.id FROM prompts p WHERE p.media = 'video' AND iif(
    EXISTS (SELECT 1 FROM jobs j WHERE j.prompt_id = p.id AND j.state = 'queued' AND j.lane <> 'chat'),
    (SELECT json_type(j.params, '$.picture_source_ids') IS NOT NULL OR json_type(j.params, '$.video_source_ids') IS NOT NULL
        FROM jobs j WHERE j.prompt_id = p.id AND j.state = 'queued' AND j.lane <> 'chat' ORDER BY j.id DESC LIMIT 1),
    (SELECT json_type(i.request, '$.ref_images') IS NOT NULL OR json_type(i.request, '$.ref_videos') IS NOT NULL
        FROM drips i WHERE i.prompt_id = p.id ORDER BY i.id DESC LIMIT 1));

-- What each was, with the places ten apart: there is room between them.
CREATE TEMP TABLE marks AS SELECT x.id, x.prompt_id, x.position * 10 AS place, x.media, p.media AS makes,
        x.prompt_id IN (SELECT id FROM follows) AS followed,
        ifnull(json_extract(x.usejson, '$.first'), 0) AS first,
        p.media = 'video' AND ifnull(json_extract(x.usejson, '$.last'), 0) AS last,
        p.media = 'video' AND ifnull(json_extract(x.usejson, '$.sound'), 0) AS sound,
        ifnull(json_extract(x.usejson, '$.off'), 0) AS off,
        ifnull(json_extract(x.usejson, '$.as'), '') AS was,
        json_extract(x.usejson, '$.frame') AS frame
    FROM sources x JOIN prompts p ON p.id = x.prompt_id;
UPDATE marks SET first = 0, last = 0 WHERE makes = 'video' AND media NOT IN ('image', 'video');

-- The end stood before the start.
CREATE TEMP TABLE swaps AS SELECT a.id AS a, b.id AS b, a.place AS aplace, b.place AS bplace FROM marks a JOIN marks b ON b.prompt_id = a.prompt_id
    WHERE a.makes = 'video' AND NOT a.followed AND a.first AND NOT a.last AND b.last AND NOT b.first AND b.place < a.place;
UPDATE marks SET place = (SELECT bplace FROM swaps WHERE a = marks.id) WHERE id IN (SELECT a FROM swaps);
UPDATE marks SET place = (SELECT aplace FROM swaps WHERE b = marks.id) WHERE id IN (SELECT b FROM swaps);

-- Every way it was used, n = 1 for the original.
CREATE TEMP TABLE uses AS SELECT id, used, row_number() OVER (PARTITION BY id ORDER BY nth) AS n FROM (
    SELECT id, 1 AS nth, 'picture' AS used FROM marks WHERE makes = 'image' AND first
    UNION ALL SELECT id, 1, 'sound' FROM marks WHERE makes IN ('speech', 'music') AND first
    UNION ALL SELECT id, 1, CASE WHEN media = 'image' THEN 'picture' WHEN media <> 'video' THEN 'sound'
            WHEN was = 'frame' THEN 'picture' WHEN was = 'audio' THEN 'sound' ELSE 'video' END
        FROM marks WHERE makes = 'video' AND followed AND NOT off
    UNION ALL SELECT id, 1, 'picture' FROM marks WHERE makes = 'video' AND NOT followed AND first
    UNION ALL SELECT id, 2, 'picture' FROM marks WHERE makes = 'video' AND NOT followed AND last
    UNION ALL SELECT id, 3, 'sound' FROM marks WHERE makes = 'video' AND NOT followed AND sound);

UPDATE sources SET position = (SELECT place FROM marks m WHERE m.id = sources.id),
    usejson = (SELECT json_patch('{}', json_object('as', (SELECT used FROM uses u WHERE u.id = m.id AND n = 1), 'frame', m.frame)) FROM marks m WHERE m.id = sources.id);

CREATE TEMP TABLE copies AS SELECT u.id, u.used, u.n, x.prompt_id, substr(x.uuid, 1, 24) || lower(hex(randomblob(6))) AS uuid
    FROM uses u JOIN sources x ON x.id = u.id WHERE u.n > 1 AND x.uuid IS NOT NULL;
INSERT INTO sources (prompt_id, position, media, uuid, file, name, width, height, length_ms, created_at, usejson, lineagejson, settingsjson)
    SELECT x.prompt_id, x.position + c.n, x.media, c.uuid, 'sources/' || x.prompt_id || '/' || c.uuid || substr(x.file, instr(x.file, x.uuid) + length(x.uuid)),
        x.name, x.width, x.height, x.length_ms, x.created_at, json_set(x.usejson, '$.as', c.used), x.lineagejson, x.settingsjson
    FROM copies c JOIN sources x ON x.id = c.id ORDER BY c.id, c.n;
INSERT INTO file_copies (src, dst, gone) SELECT x.file, y.file, 0 FROM copies c JOIN sources x ON x.id = c.id JOIN sources y ON y.uuid = c.uuid;
INSERT INTO search (kind, ref_id, text) SELECT 'source', y.id, y.name FROM copies c JOIN sources y ON y.uuid = c.uuid WHERE y.name <> '';

INSERT INTO sources (prompt_id, position, media, created_at, usejson)
    SELECT prompt_id, place - 1, 'image', strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), '{"as":"picture"}' FROM marks m
    WHERE makes = 'video' AND NOT followed AND last AND NOT EXISTS (SELECT 1 FROM marks f WHERE f.prompt_id = m.prompt_id AND f.first);

UPDATE sources SET position = o.n FROM (SELECT id, row_number() OVER (PARTITION BY prompt_id ORDER BY position, id) - 1 AS n FROM sources) o
    WHERE o.id = sources.id;

-- What a video ends with was not in its lineage: added where it is still there. One it begins with too is.
CREATE TEMP TABLE ends AS SELECT i.id, e.source, e.frame FROM drips i JOIN (
        SELECT id, coalesce(json_extract(request, '$.last_frame_image.source_id'), json_extract(request, '$.last_frame_image.drip_id')) AS source,
            coalesce(json_extract(request, '$.first_frame_image.source_id'), json_extract(request, '$.first_frame_image.drip_id'), 0) AS start,
            json_extract(request, '$.last_frame_image.frame') AS frame
        FROM drips WHERE media = 'video') e ON e.id = i.id
    WHERE e.source <> e.start AND NOT EXISTS (SELECT 1 FROM json_each(i.lineagejson, '$.with') w WHERE json_extract(w.value, '$.end'));
UPDATE drips SET lineagejson = json_set(lineagejson, '$.with', json_insert(ifnull(json_extract(lineagejson, '$.with'), '[]'), '$[#]', json(o.origin)))
    FROM (SELECT e.id, json_patch('{}', json_object('drip', x.id, 'uuid', x.uuid, 'media', x.media, 'prompt', x.prompt_id, 'revision', 0, 'rev', 0,
            'made', 'start', 'seed', 0, 'at', coalesce(e.frame, json_extract(x.lineagejson, '$.at')), 'end', json('true'),
            'from', json(json_extract(x.lineagejson, '$.origin')))) AS origin
        FROM ends e JOIN sources x ON x.id = e.source) o
    WHERE o.id = drips.id;

DROP TABLE follows;
DROP TABLE marks;
DROP TABLE swaps;
DROP TABLE uses;
DROP TABLE copies;
DROP TABLE ends;
