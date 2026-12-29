package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/skodak/sloppator/go/internal/safefile"
)

// firstVersion is the version of the first public schema, from which all upgrades start. Private builds
// had the ones before.
const firstVersion = 6

// appID ("slop") marks the database as one of ours (PRAGMA application_id). Early private
// builds made some without it, with versions up to 19.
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
//
// A step that moves files names them in the temporary table file_copies: src and dst relative to the
// stash, each with all that is kept beside it (allFiles). They are copied before the commit, and those
// with gone = 1 deleted after it, so that it can stop anywhere and be done again.
var upgrades = []string{
	sourcesStep,
	// 7 to 8: an image prompt edits when one of its sources is marked, so nothing else has to say it.
	`ALTER TABLE prompts DROP COLUMN kind`,
	// 8 to 9: videos among the source media.
	`ALTER TABLE sources ADD COLUMN settingsjson TEXT NOT NULL DEFAULT '{}'`,
	// 9 to 10: a song is one text, style and lyrics. No published version made songs.
	`UPDATE prompts AS p SET draft_text = ifnull(draft_text, v.text) || char(10, 10) || ltrim(ifnull(draft_lyrics, v.lyrics), char(10))
		FROM prompt_revisions v WHERE v.prompt_id = p.id AND v.number = (SELECT max(number) FROM prompt_revisions WHERE prompt_id = p.id)
			AND ifnull(draft_text, draft_lyrics) IS NOT NULL AND ifnull(draft_lyrics, v.lyrics) <> '';
	UPDATE prompt_revisions SET text = text || char(10, 10) || ltrim(lyrics, char(10)) WHERE lyrics <> '';
	UPDATE search SET text = (SELECT text FROM prompt_revisions WHERE id = ref_id)
		WHERE kind = 'revision' AND ref_id IN (SELECT id FROM prompt_revisions WHERE lyrics <> '');
	ALTER TABLE prompts DROP COLUMN draft_lyrics;
	ALTER TABLE prompt_revisions DROP COLUMN lyrics`,
	marksStep,
	selectionsStep,
	partsStep,
}

//go:embed upgrades/v7-sources.sql
var sourcesStep string

//go:embed upgrades/v11-marks.sql
var marksStep string

//go:embed upgrades/v12-selections.sql
var selectionsStep string

//go:embed upgrades/v13-parts.sql
var partsStep string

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
	if _, err := c.ExecContext(ctx, `DROP TABLE IF EXISTS temp.file_copies; CREATE TEMP TABLE file_copies (src TEXT, dst TEXT, gone INTEGER)`); err != nil {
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
	gone, err := copyFiles(ctx, c, filepath.Dir(path))
	if err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, `DROP TABLE temp.file_copies`); err != nil {
		return err
	}
	if from < target {
		if _, err := c.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, target)); err != nil {
			return err
		}
	}
	if _, err := c.ExecContext(ctx, `COMMIT`); err != nil {
		return err
	}
	for _, f := range gone {
		removeFiles(f)
	}
	fmt.Fprintf(os.Stderr, "database upgraded to version %d; the old one is kept as %s\n", target, backup)
	return nil
}

// copyFiles copies those of file_copies and returns which are to be deleted when all is done. One that is missing
// changes nothing: it was so before, and --doctor tells.
func copyFiles(ctx context.Context, c *sql.Conn, dir string) (gone []string, err error) {
	rows, err := c.QueryContext(ctx, `SELECT src, dst, gone FROM file_copies`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var src, dst string
		var del bool
		if err := rows.Scan(&src, &dst, &del); err != nil {
			return nil, err
		}
		src, dst = filepath.Join(dir, filepath.FromSlash(src)), filepath.Join(dir, filepath.FromSlash(dst))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return nil, err
		}
		from, to := allFiles(src), allFiles(dst)
		for _, f := range frameFiles(src) { // of a video
			from, to = append(from, f), append(to, strings.TrimSuffix(dst, filepath.Ext(dst))+strings.TrimPrefix(f, strings.TrimSuffix(src, filepath.Ext(src))))
		}
		for i, f := range from {
			data, err := os.ReadFile(f)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return nil, err
			}
			if err := safefile.Write(to[i], data); err != nil {
				return nil, err
			}
		}
		if del {
			gone = append(gone, src)
		}
	}
	return gone, rows.Err()
}
