package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

// firstVersion is the oldest database that can be upgraded. Versions 1 to 5 existed only
// before anyone but the author had a stash; their steps are gone.
const firstVersion = 6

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
	// 6 to 7: "needs work" is gone; images are marked to be made again later, as jobs
	// that wait until started.
	`ALTER TABLE prompts DROP COLUMN needs_work;
	CREATE TABLE new_jobs (
		id          INTEGER PRIMARY KEY,
		group_id    INTEGER NOT NULL,
		lane        TEXT    NOT NULL CHECK (lane IN ('chat','priority','background')),
		state       TEXT    NOT NULL DEFAULT 'queued' CHECK (state IN ('marked','queued','running','done','failed','cancelled')),
		position    REAL    NOT NULL,
		prompt_id   INTEGER REFERENCES prompts(id) ON DELETE CASCADE,
		params      TEXT    NOT NULL CHECK (json_valid(params)),
		error       TEXT,
		attempts    INTEGER NOT NULL DEFAULT 0,
		created_at  TEXT    NOT NULL,
		started_at  TEXT,
		finished_at TEXT
	);
	INSERT INTO new_jobs SELECT id, group_id, lane, state, position, prompt_id, params, error, attempts, created_at, started_at, finished_at FROM jobs;
	DROP TABLE jobs;
	ALTER TABLE new_jobs RENAME TO jobs;
	CREATE INDEX jobs_queue ON jobs(lane, position) WHERE state = 'queued'`,
	// 7 to 8: flags are a list of their own, in order, not jobs that wait.
	`CREATE TABLE flags (
		image_id INTEGER PRIMARY KEY REFERENCES images(id) ON DELETE CASCADE,
		position INTEGER NOT NULL
	);
	CREATE INDEX flags_order ON flags(position);
	INSERT OR IGNORE INTO flags (image_id, position)
		SELECT json_extract(params, '$.source_image_id'), id FROM jobs
		WHERE state = 'marked' AND json_extract(params, '$.source_image_id') IN (SELECT id FROM images) ORDER BY id;
	DELETE FROM jobs WHERE state = 'marked';
	CREATE TABLE new_jobs (
		id          INTEGER PRIMARY KEY,
		group_id    INTEGER NOT NULL,
		lane        TEXT    NOT NULL CHECK (lane IN ('chat','priority','background')),
		state       TEXT    NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','done','failed','cancelled')),
		position    REAL    NOT NULL,
		prompt_id   INTEGER REFERENCES prompts(id) ON DELETE CASCADE,
		params      TEXT    NOT NULL CHECK (json_valid(params)),
		error       TEXT,
		attempts    INTEGER NOT NULL DEFAULT 0,
		created_at  TEXT    NOT NULL,
		started_at  TEXT,
		finished_at TEXT
	);
	INSERT INTO new_jobs SELECT id, group_id, lane, state, position, prompt_id, params, error, attempts, created_at, started_at, finished_at FROM jobs;
	DROP TABLE jobs;
	ALTER TABLE new_jobs RENAME TO jobs;
	CREATE INDEX jobs_queue ON jobs(lane, position) WHERE state = 'queued'`,
	// 8 to 9: archives, folder items that own copies of images and photos.
	`CREATE TABLE archives (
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
	    name            TEXT    NOT NULL DEFAULT '',  -- the uploaded file's name, a label only
	    width           INTEGER NOT NULL,
	    height          INTEGER NOT NULL,
	    source_image_id INTEGER REFERENCES images(id) ON DELETE SET NULL,  -- copied from; a label only
	    created_at      TEXT    NOT NULL,
	    viewed_at       TEXT                    -- looked at last: the "Last viewed" of new edits
	);
	CREATE INDEX archive_files_order ON archive_files(archive_id, position);
	CREATE INDEX archive_files_viewed ON archive_files(viewed_at)`,
	// 9 to 10: the notes of revisions (what Ask AI was asked) in the search index.
	`INSERT INTO search (kind, ref_id, text) SELECT 'note', id, note FROM prompt_versions WHERE note <> ''`,
	// 10 to 11: chats with the chat model; and the notes of edits' starts (their file names)
	// that version 10 left out of the index.
	`CREATE TABLE chats (
	    id          INTEGER PRIMARY KEY,
	    title       TEXT    NOT NULL DEFAULT '',
	    created_at  TEXT    NOT NULL,
	    updated_at  TEXT    NOT NULL           -- the last message: the list is newest first
	);
	CREATE TABLE chat_messages (
	    id          INTEGER PRIMARY KEY,
	    chat_id     INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
	    role        TEXT    NOT NULL CHECK (role IN ('user','assistant')),
	    text        TEXT    NOT NULL,
	    created_at  TEXT    NOT NULL
	);
	CREATE INDEX chat_messages_chat ON chat_messages(chat_id, id);
	INSERT INTO search (kind, ref_id, text) SELECT 'note', id, note FROM prompt_versions
		WHERE note <> '' AND id NOT IN (SELECT ref_id FROM search WHERE kind = 'note')`, // starts of edits made since 10
	// 11 to 12: archive items have names the user may change, also copies of images, which
	// had none: the title of the prompt (else the first 40 characters of the revision's
	// first line, else its number) and the revision, as Store.ImageLabel; and names are searched.
	`WITH c AS (SELECT f.id, p.id AS pid, p.title, v.number,
			trim(substr(trim(v.text), 1, instr(trim(v.text) || char(10), char(10)) - 1)) AS line
			FROM archive_files f JOIN images i ON i.id = f.source_image_id JOIN prompts p ON p.id = i.prompt_id
			JOIN prompt_versions v ON v.id = i.prompt_version_id WHERE f.name = ''),
		l AS (SELECT id, coalesce(nullif(trim(title), ''),
			nullif(CASE WHEN length(line) > 40 THEN trim(substr(line, 1, 40)) || '…' ELSE line END, ''),
			'#' || pid) || ' rev' || number AS name FROM c)
	UPDATE archive_files SET name = (SELECT name FROM l WHERE l.id = archive_files.id) WHERE id IN (SELECT id FROM l);
	INSERT INTO search (kind, ref_id, text) SELECT 'archivefile', id, name FROM archive_files WHERE name <> ''`,
	// 12 to 13: what Ask AI was asked, and what became of the answers.
	`CREATE TABLE asks (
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
	    version_id  INTEGER REFERENCES prompt_versions(id) ON DELETE SET NULL,  -- made by Accept
	    asked_at    TEXT    NOT NULL,
	    answered_at TEXT    NOT NULL
	);
	CREATE INDEX asks_request ON asks(kind, request);
	CREATE INDEX asks_prompt ON asks(prompt_id);
	CREATE TRIGGER asks_prompt_gone BEFORE DELETE ON prompts BEGIN
	    UPDATE asks SET base_text = '', answer = '' WHERE prompt_id = OLD.id;
	END`,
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
