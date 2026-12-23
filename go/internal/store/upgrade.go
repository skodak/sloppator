package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

// firstVersion is the oldest database that can be upgraded; only the author ever had
// older ones. To drop the steps once no older stash is left: set it to SchemaVersion,
// empty upgrades, and freeze schema.sql as testdata/schema-v<firstVersion>.sql.
const firstVersion = 13

// upgrades bring an existing database up to schema.sql, keeping its data:
// upgrades[0] is the SQL that turns firstVersion into the next one, and so on.
//
// To change the schema: edit schema.sql (it creates new databases) and append
// one step here that makes the same change. Never edit a step once a database
// may have run it. TestUpgradesMatchSchema compares the two results.
//
// Foreign keys are off while the steps run, so a step may rebuild a table
// (create new, copy, drop old, rename); they are checked before the commit.
var upgrades = []string{
	// 14: images.origin may be any word, and upscale and replay became redraw and
	// regenerate, as in the UI. The columns are named, as old stashes have them in another order.
	`CREATE TABLE images_new (
    id                INTEGER PRIMARY KEY,
    uuid              TEXT    NOT NULL UNIQUE,
    prompt_id         INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    prompt_version_id INTEGER NOT NULL REFERENCES prompt_versions(id) ON DELETE CASCADE,
    job_id            INTEGER REFERENCES jobs(id) ON DELETE SET NULL,
    origin            TEXT    NOT NULL DEFAULT 'generate',
    source_image_id   INTEGER REFERENCES images(id) ON DELETE SET NULL,
    created_at        TEXT    NOT NULL,
    file              TEXT    NOT NULL,
    config_name       TEXT    NOT NULL,
    endpoint          TEXT    NOT NULL,
    model             TEXT    NOT NULL,
    prompt            TEXT    NOT NULL,
    negative_prompt   TEXT    NOT NULL DEFAULT '',
    size              TEXT    NOT NULL,
    seed              INTEGER NOT NULL,
    steps             INTEGER NOT NULL DEFAULT 0,
    guidance_scale    REAL,
    loras             TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(loras)),
    request           TEXT    NOT NULL CHECK (json_valid(request)),
    duration_ms       INTEGER NOT NULL DEFAULT 0,
    favorite          INTEGER NOT NULL DEFAULT 0,
    seen              INTEGER NOT NULL DEFAULT 0,
    viewed_at         TEXT
);
INSERT INTO images_new (id, uuid, prompt_id, prompt_version_id, job_id, origin, source_image_id, created_at, file,
	config_name, endpoint, model, prompt, negative_prompt, size, seed, steps, guidance_scale,
	loras, request, duration_ms, favorite, seen, viewed_at)
	SELECT id, uuid, prompt_id, prompt_version_id, job_id,
	CASE origin WHEN 'upscale' THEN 'redraw' WHEN 'replay' THEN 'regenerate' ELSE origin END,
	source_image_id, created_at, file, config_name, endpoint, model, prompt, negative_prompt,
	size, seed, steps, guidance_scale, loras, request, duration_ms, favorite, seen, viewed_at
	FROM images;
DROP TABLE images;
ALTER TABLE images_new RENAME TO images;
CREATE INDEX images_prompt  ON images(prompt_id, id);
CREATE INDEX images_version ON images(prompt_version_id);
CREATE INDEX images_unseen  ON images(prompt_id) WHERE seen = 0;
UPDATE jobs SET params = json_set(params, '$.origin', 'redraw') WHERE lane <> 'chat' AND json_extract(params, '$.origin') = 'upscale';
UPDATE jobs SET params = json_set(params, '$.origin', 'regenerate') WHERE lane <> 'chat' AND json_extract(params, '$.origin') = 'replay';`,
	// 15: the texts of a prompt are its revisions, as in the UI; "version" is that of the database.
	`ALTER TABLE prompt_versions RENAME TO prompt_revisions;
ALTER TABLE images RENAME COLUMN prompt_version_id TO prompt_revision_id;
ALTER TABLE asks RENAME COLUMN version_id TO revision_id;
DROP INDEX images_version;
CREATE INDEX images_revision ON images(prompt_revision_id);
UPDATE search SET kind = 'revision' WHERE kind = 'version';
UPDATE jobs SET params = json_remove(json_set(params, '$.revision_id', json_extract(params, '$.version_id')), '$.version_id')
	WHERE lane <> 'chat' AND json_type(params, '$.version_id') IS NOT NULL;`,
	// 16: a model with its settings is a model preset, no longer also a "config".
	`ALTER TABLE folders RENAME COLUMN config_name TO preset_name;
ALTER TABLE prompts RENAME COLUMN config_name TO preset_name;
ALTER TABLE images RENAME COLUMN config_name TO preset_name;
UPDATE jobs SET params = json_remove(json_set(params, '$.preset_name', json_extract(params, '$.config_name')), '$.config_name')
	WHERE lane <> 'chat' AND json_type(params, '$.config_name') IS NOT NULL;`,
	// 17: how the chat model talks is chosen for each chat.
	`ALTER TABLE chats ADD COLUMN personality TEXT NOT NULL DEFAULT '';`,
	// 18: a chat shows the prompts made from its answers.
	`CREATE TABLE chat_prompts (
    prompt_id   INTEGER PRIMARY KEY REFERENCES prompts(id) ON DELETE CASCADE,
    message_id  INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
    block       INTEGER NOT NULL            -- which code block of the message, from 0
);
CREATE INDEX chat_prompts_message ON chat_prompts(message_id);`,
	// 19: a prompt can be shown in more than one chat.
	`CREATE TEMP TABLE chat_prompts_18 AS SELECT message_id, block, prompt_id FROM chat_prompts;
DROP TABLE chat_prompts;
CREATE TABLE chat_prompts (
    message_id  INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
    block       INTEGER NOT NULL,           -- which code block of the message, from 0
    prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
    PRIMARY KEY (message_id, block, prompt_id)
) WITHOUT ROWID;
CREATE INDEX chat_prompts_prompt ON chat_prompts(prompt_id);
INSERT INTO chat_prompts (message_id, block, prompt_id) SELECT message_id, block, prompt_id FROM temp.chat_prompts_18;
DROP TABLE temp.chat_prompts_18;`,
}

// SchemaVersion is the version of schema.sql, kept in PRAGMA user_version.
var SchemaVersion = firstVersion + len(upgrades)

// upgrade runs the steps a database at version from still needs, all or
// nothing, after copying the database to a backup file beside it.
func upgrade(db *sql.DB, path string, from int, steps []string) (err error) {
	ctx := context.Background()
	backup := fmt.Sprintf("%s.v%d-%s.bak", strings.TrimSuffix(path, ".sqlite"), from, time.Now().Format("20060102-150405.000"))
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, backup); err != nil {
		return fmt.Errorf("backup before the database upgrade: %w", err)
	}
	if err := os.Chmod(backup, 0o600); err != nil {
		return err
	}

	// One connection: the pragma and the transaction belong together.
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil { // no effect inside a transaction
		return err
	}
	defer c.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
	if _, err := c.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			c.ExecContext(ctx, `ROLLBACK`)
			err = fmt.Errorf("database upgrade failed, nothing was changed: %w", err)
		}
	}()
	// Another process may have upgraded it while this one waited.
	if err := c.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&from); err != nil {
		return err
	}
	target := firstVersion + len(steps)
	for v := from; v < target; v++ {
		if _, err := c.ExecContext(ctx, steps[v-firstVersion]); err != nil {
			return fmt.Errorf("version %d to %d: %w", v, v+1, err)
		}
	}
	var broken int
	if err := c.QueryRowContext(ctx, `SELECT count(*) FROM pragma_foreign_key_check`).Scan(&broken); err != nil {
		return err
	}
	if broken > 0 {
		return fmt.Errorf("%d rows would point at missing rows", broken)
	}
	if from < target {
		if _, err := c.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, target)); err != nil {
			return err
		}
	}
	if _, err := c.ExecContext(ctx, `COMMIT`); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "database upgraded to version %d; the old one is kept as %s\n", target, backup)
	return nil
}
