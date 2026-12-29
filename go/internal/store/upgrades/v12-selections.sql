-- Version 11 to 12: a revision is its text and what is used of the source media, each with its place, which outlives what is in it.
ALTER TABLE sources ADD COLUMN slot INTEGER NOT NULL DEFAULT 0;
UPDATE sources SET slot = id;
ALTER TABLE prompt_revisions ADD COLUMN usesjson TEXT;

-- The marks of now are those of the current revision, unless there is unsaved text: then they belong to that.
CREATE TEMP TABLE current AS SELECT v.id, v.prompt_id FROM prompt_revisions v JOIN prompts p ON p.id = v.prompt_id
    WHERE p.draft_text IS NULL AND v.number = (SELECT max(number) FROM prompt_revisions WHERE prompt_id = p.id);
UPDATE prompt_revisions SET usesjson = (SELECT json_group_array(json(one)) FROM (
        SELECT json_patch('{}', json_object('slot', x.id, 'source', x.id, 'uuid', ifnull(x.uuid, ''), 'media', x.media, 'as', json_extract(x.usejson, '$.as'),
            'frame', iif(x.media = 'video' AND json_extract(x.usejson, '$.as') = 'picture', json_extract(x.usejson, '$.frame'), NULL), 'lineage', json(x.lineagejson))) AS one
        FROM sources x WHERE x.prompt_id = prompt_revisions.prompt_id AND json_extract(x.usejson, '$.as') IS NOT NULL ORDER BY x.position, x.id))
    WHERE id IN (SELECT id FROM current);

-- The others: what the newest result was made from, but for redraws, which are made from a result. Without one it stays unknown.
CREATE TEMP TABLE newest AS SELECT max(i.id) AS id, i.prompt_revision_id AS revision FROM drips i
    WHERE i.origin <> 'redraw' AND i.prompt_revision_id NOT IN (SELECT id FROM current) GROUP BY i.prompt_revision_id;
CREATE TEMP TABLE sent AS SELECT revision, drip, nth, used, coalesce(json_extract(ref, '$.source_id'), json_extract(ref, '$.drip_id')) AS source, json_extract(ref, '$.frame') AS frame FROM (
    SELECT n.revision, i.id AS drip, k.nth * 1000 AS nth, k.used, json_extract(i.request, k.path) AS ref
        FROM newest n JOIN drips i ON i.id = n.id JOIN (SELECT 1 AS nth, '$.image' AS path, 'picture' AS used UNION ALL SELECT 2, '$.first_frame_image', 'picture'
            UNION ALL SELECT 3, '$.last_frame_image', 'picture' UNION ALL SELECT 6, '$.audio', 'sound' UNION ALL SELECT 6, '$.ref_audio', 'sound' UNION ALL SELECT 6, '$.src_audio', 'sound') k
        WHERE json_type(i.request, k.path) = 'object'
    UNION ALL SELECT n.revision, i.id, k.nth * 1000 + e.key, k.used, e.value
        FROM newest n JOIN drips i ON i.id = n.id JOIN (SELECT 4 AS nth, '$.ref_images' AS path, 'picture' AS used UNION ALL SELECT 5, '$.ref_videos', 'video'
            UNION ALL SELECT 7, '$.ref_audios', 'sound') k, json_each(i.request, k.path) e
        WHERE e.type = 'object');
DELETE FROM sent WHERE source IS NULL;
-- One used twice, before each had a mark of its own: only the first time.
DELETE FROM sent WHERE EXISTS (SELECT 1 FROM sent o WHERE o.revision = sent.revision AND o.source = sent.source AND o.nth < sent.nth);

UPDATE prompt_revisions SET usesjson = (SELECT json_group_array(json(one)) FROM (
        SELECT json_patch('{}', json_object('slot', t.source, 'source', t.source, 'uuid', coalesce(x.uuid, json_extract(o.value, '$.uuid'), 'gone'),
            'media', coalesce(x.media, json_extract(o.value, '$.media'), 'image'), 'as', t.used,
            'frame', iif(t.used = 'picture' AND coalesce(x.media, json_extract(o.value, '$.media')) = 'video', coalesce(t.frame, json_extract(o.value, '$.at')), NULL),
            'lineage', json(coalesce(x.lineagejson, json_patch('{}', json_object('origin', json(json_extract(o.value, '$.from')),
                'at', iif(json_extract(o.value, '$.media') = 'video', NULL, json_extract(o.value, '$.at')))), '{}')))) AS one
        FROM sent t LEFT JOIN sources x ON x.id = t.source
            LEFT JOIN (SELECT i.id AS drip, w.value FROM drips i, json_each(json_insert(ifnull(json_extract(i.lineagejson, '$.with'), '[]'), '$[#]', json(json_extract(i.lineagejson, '$.origin')))) w
                WHERE json_extract(w.value, '$.made') = 'start') o ON o.drip = t.drip AND json_extract(o.value, '$.drip') = t.source
        WHERE t.revision = prompt_revisions.id GROUP BY t.nth ORDER BY t.nth))
    WHERE id IN (SELECT revision FROM newest);

DROP TABLE current;
DROP TABLE newest;
DROP TABLE sent;
