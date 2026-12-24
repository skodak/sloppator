package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// firstVersion is the version of the first public schema, from which all upgrades start.
const firstVersion = 1

// appID ("slop") marks the database as one of ours (PRAGMA application_id). The private
// builds before the first version made some without it, with versions up to 19.
const appID = 0x736c6f70

var errOldBuild = errors.New("this stash is from a build of sloppator before its first version, which cannot be opened any more")

// upgrades bring an existing database up to schema.sql, keeping its data:
// upgrades[0] is the SQL that turns firstVersion into the next one, and so on.
//
// To change the schema: edit schema.sql (it creates new databases) and append
// one step here that makes the same change. Never edit a step once a database
// may have run it. TestUpgradesMatchSchema compares the two results.
//
// Foreign keys are off while the steps run, so a step may rebuild a table
// (create new, copy, drop old, rename); they are checked before the commit. Such a
// step has to keep the table's row in sqlite_sequence, the highest id ever given.
var upgrades = []string{
	// 1 to 2: how an archive item was made, for stitched videos.
	`ALTER TABLE archive_files ADD COLUMN settingsjson TEXT NOT NULL DEFAULT '{}'`,
	// 2 to 3: the lineage (origins.go) of images, videos and archive items, as far as their source is still there. The parts
	// of a stitched video move there, with what is known about them.
	`ALTER TABLE drips ADD COLUMN lineagejson TEXT NOT NULL DEFAULT '{}';
	ALTER TABLE archive_files ADD COLUMN lineagejson TEXT NOT NULL DEFAULT '{}';
	UPDATE drips SET lineagejson = (SELECT json_object('origin', json_object('drip', d.id, 'uuid', d.uuid, 'media', d.media, 'prompt', d.prompt_id,
			'revision', d.prompt_revision_id, 'rev', v.number, 'made', d.origin, 'seed', d.seed)) FROM drips d JOIN prompt_revisions v ON v.id = d.prompt_revision_id
		WHERE d.id = drips.source_drip_id) WHERE source_drip_id IS NOT NULL;
	UPDATE archive_files SET lineagejson = (SELECT json_object('origin', json_object('drip', d.id, 'uuid', d.uuid, 'media', d.media, 'prompt', d.prompt_id,
			'revision', d.prompt_revision_id, 'rev', v.number, 'made', d.origin, 'seed', d.seed)) FROM drips d JOIN prompt_revisions v ON v.id = d.prompt_revision_id
		WHERE d.id = archive_files.source_drip_id) WHERE source_drip_id IS NOT NULL;
	UPDATE archive_files SET settingsjson = json_remove(settingsjson, '$.stitch'),
		lineagejson = json_object('stitch', json((SELECT json_group_array(json_patch(json_remove(e.value, '$.name'), coalesce(
			(SELECT json_object('uuid', p.uuid, 'origin', json_extract(p.lineagejson, '$.origin'))
				FROM archive_files p WHERE p.id = json_extract(e.value, '$.id')), '{}')))
			FROM json_each(archive_files.settingsjson, '$.stitch') e)))
		WHERE json_type(settingsjson, '$.stitch') = 'array'`,
	// 3 to 4: the star of an archive item.
	`ALTER TABLE archive_files ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0`,
	// 4 to 5: which model wrote an answer of a chat.
	`ALTER TABLE chat_messages ADD COLUMN model TEXT NOT NULL DEFAULT ''`,
	// 5 to 6: chats kept at the top of the list.
	`ALTER TABLE chats ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`,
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
