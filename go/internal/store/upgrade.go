package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

// upgrades bring an existing database up to schema.sql, keeping its data:
// upgrades[0] is the SQL that turns version 1 into version 2, and so on.
//
// To change the schema: edit schema.sql (it creates new databases) and append
// one step here that makes the same change. Never edit a step once a database
// may have run it. TestUpgradesMatchSchema compares the two results.
//
// Foreign keys are off while the steps run, so a step may rebuild a table
// (create new, copy, drop old, rename); they are checked before the commit.
var upgrades = []string{
	// 1 to 2: the version source 'manual' is now called 'edit'.
	`CREATE TABLE new_versions (
		id          INTEGER PRIMARY KEY,
		prompt_id   INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
		number      INTEGER NOT NULL,
		text        TEXT    NOT NULL,
		source      TEXT    NOT NULL CHECK (source IN ('edit','ai','describe','restore','cli','copy')),
		note        TEXT    NOT NULL DEFAULT '',
		created_at  TEXT    NOT NULL,
		UNIQUE (prompt_id, number)
	);
	INSERT INTO new_versions (id, prompt_id, number, text, source, note, created_at)
		SELECT id, prompt_id, number, text, CASE source WHEN 'manual' THEN 'edit' ELSE source END, note, created_at FROM prompt_versions;
	DROP TABLE prompt_versions;
	ALTER TABLE new_versions RENAME TO prompt_versions;
	CREATE TABLE new_versions (
		id          INTEGER PRIMARY KEY,
		snippet_id  INTEGER NOT NULL REFERENCES snippets(id) ON DELETE CASCADE,
		number      INTEGER NOT NULL,
		text        TEXT    NOT NULL,
		source      TEXT    NOT NULL CHECK (source IN ('edit','ai','restore')),
		note        TEXT    NOT NULL DEFAULT '',
		created_at  TEXT    NOT NULL,
		UNIQUE (snippet_id, number)
	);
	INSERT INTO new_versions (id, snippet_id, number, text, source, note, created_at)
		SELECT id, snippet_id, number, text, CASE source WHEN 'manual' THEN 'edit' ELSE source END, note, created_at FROM snippet_versions;
	DROP TABLE snippet_versions;
	ALTER TABLE new_versions RENAME TO snippet_versions`,
	// 2 to 3: collections.
	`CREATE TABLE collections (
		id INTEGER PRIMARY KEY,
		folder_id INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
		position INTEGER NOT NULL,
		title TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX collections_folder ON collections(folder_id, position);
	CREATE TABLE collection_images (
		collection_id INTEGER NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
		image_id INTEGER NOT NULL REFERENCES images(id) ON DELETE CASCADE,
		position INTEGER NOT NULL,
		cover INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (collection_id, image_id)
	) WITHOUT ROWID;
	CREATE INDEX collection_images_image ON collection_images(image_id)`,
	// 3 to 4: snippets and template values, which never got a UI, are gone.
	// The first table stops the upgrade should there be any after all.
	`CREATE TEMP TABLE unused (n INTEGER, CONSTRAINT "snippets or template values are in use" CHECK (n = 0));
	INSERT INTO unused SELECT (SELECT count(*) FROM snippets) + (SELECT count(*) FROM template_values)
		+ (SELECT count(*) FROM images WHERE template_values <> '{}');
	DROP TABLE unused;
	DROP TABLE image_snippets;
	DROP TABLE snippet_versions;
	DROP TABLE snippets;
	DROP TABLE template_values;
	DELETE FROM search WHERE kind = 'snippet';
	ALTER TABLE images DROP COLUMN template_values`,
	// 4 to 5: prompts that edit an image, and when an image was last looked at.
	`ALTER TABLE prompts ADD COLUMN kind TEXT NOT NULL DEFAULT 'generate' CHECK (kind IN ('generate','edit'));
	ALTER TABLE prompts ADD COLUMN base_image_id INTEGER REFERENCES images(id) ON DELETE SET NULL;
	CREATE TABLE new_images (
		id                INTEGER PRIMARY KEY,
		uuid              TEXT    NOT NULL UNIQUE,
		prompt_id         INTEGER NOT NULL REFERENCES prompts(id) ON DELETE CASCADE,
		prompt_version_id INTEGER NOT NULL REFERENCES prompt_versions(id) ON DELETE CASCADE,
		job_id            INTEGER REFERENCES jobs(id) ON DELETE SET NULL,
		origin            TEXT    NOT NULL DEFAULT 'generate' CHECK (origin IN ('generate','replay','upscale','start','edit')),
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
	INSERT INTO new_images (id, uuid, prompt_id, prompt_version_id, job_id, origin, source_image_id, created_at, file, config_name, endpoint, model,
		prompt, negative_prompt, size, seed, steps, guidance_scale, loras, request, duration_ms, favorite, seen)
		SELECT id, uuid, prompt_id, prompt_version_id, job_id, origin, source_image_id, created_at, file, config_name, endpoint, model,
		prompt, negative_prompt, size, seed, steps, guidance_scale, loras, request, duration_ms, favorite, seen FROM images;
	DROP TABLE images;
	ALTER TABLE new_images RENAME TO images;
	CREATE INDEX images_prompt ON images(prompt_id, id);
	CREATE INDEX images_version ON images(prompt_version_id);
	CREATE INDEX images_unseen ON images(prompt_id) WHERE seen = 0`,
	// 5 to 6: folder names may have spaces and any letters.
	`CREATE TABLE new_folders (
		id          INTEGER PRIMARY KEY,
		parent_id   INTEGER REFERENCES folders(id) ON DELETE CASCADE,
		position    INTEGER NOT NULL,
		name        TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
		config_name TEXT,
		created_at  TEXT    NOT NULL,
		updated_at  TEXT    NOT NULL
	);
	INSERT INTO new_folders (id, parent_id, position, name, config_name, created_at, updated_at)
		SELECT id, parent_id, position, name, config_name, created_at, updated_at FROM folders;
	DROP TABLE folders;
	ALTER TABLE new_folders RENAME TO folders;
	CREATE INDEX folders_parent ON folders(parent_id, position);
	CREATE UNIQUE INDEX folders_name ON folders(ifnull(parent_id, 0), name COLLATE NOCASE)`,
}

// SchemaVersion is the version of schema.sql, kept in PRAGMA user_version.
var SchemaVersion = 1 + len(upgrades)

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
	target := 1 + len(steps)
	for v := from; v < target; v++ {
		if _, err := c.ExecContext(ctx, steps[v-1]); err != nil {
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
