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
