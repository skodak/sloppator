package store

import (
	"database/sql"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The schema of firstVersion, frozen: every upgrade path starts here. A test fails when
// schema.sql changes without a step in upgrades.
//
//go:embed testdata/schema-v1.sql
var firstSchema string

func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// oldest makes a database of firstVersion with a folder, a prompt and a revision.
func oldest(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "database.sqlite")
	db := openRaw(t, path)
	for _, q := range []string{firstSchema, fmt.Sprintf(`PRAGMA application_id = %d; PRAGMA user_version = %d`, appID, firstVersion),
		`INSERT INTO folders (id, position, name, created_at, updated_at) VALUES (1, 0, 'Comic', 'x', 'x')`,
		`INSERT INTO prompts (id, folder_id, position, title, created_at, updated_at) VALUES (7, 1, 0, 'keeper', 'x', 'x')`,
		`INSERT INTO prompt_revisions (prompt_id, number, text, source, created_at) VALUES (7, 1, 'a lighthouse', 'edit', 'x')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db, path
}

func backups(t *testing.T, path string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(filepath.Dir(path), "*.bak"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func scan[T any](t *testing.T, db *sql.DB, q string) (v T) {
	t.Helper()
	if err := db.QueryRow(q).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

// structure describes tables and indexes independently of how the SQL that
// made them was written.
func structure(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	rows, err := db.Query(`
		SELECT m.name, 'column ' || c.name || ' ' || c.type || ' ' || c."notnull" || ' ' || ifnull(c.dflt_value, '-') || ' ' || c.pk
			FROM sqlite_master m, pragma_table_xinfo(m.name) c WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%'
		UNION ALL SELECT m.name, 'ref ' || f."from" || ' ' || f."table" || ' ' || ifnull(f."to", '') || ' ' || f.on_delete
			FROM sqlite_master m, pragma_foreign_key_list(m.name) f WHERE m.type = 'table'
		UNION ALL SELECT tbl_name, 'index ' || name || ' ' || ifnull(sql, '') FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL
		ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table, what string
		if err := rows.Scan(&table, &what); err != nil {
			t.Fatal(err)
		}
		out[table] = append(out[table], strings.Join(strings.Fields(what), " "))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// The oldest database, upgraded, has the structure schema.sql creates.
func TestUpgradesMatchSchema(t *testing.T) {
	old, path := oldest(t)
	if err := initSchema(old, path, schema, upgrades); err != nil {
		t.Fatal(err)
	}
	got, want := structure(t, old), structure(t, openTest(t).DB)
	if len(want) < 10 {
		t.Fatalf("only %d tables compared", len(want))
	}
	for table := range want {
		if !reflect.DeepEqual(got[table], want[table]) {
			t.Errorf("%s differs\nupgraded: %q\nschema.sql: %q", table, got[table], want[table])
		}
	}
	for table := range got {
		if want[table] == nil {
			t.Errorf("%s exists only after upgrades", table)
		}
	}
	if s := scan[string](t, old, `SELECT text FROM prompt_revisions WHERE prompt_id = 7`); s != "a lighthouse" {
		t.Errorf("text %q", s)
	}
}

// A stash of a private build has a version, perhaps one that is ours too by now, but not our
// mark: it is refused and left alone.
func TestOldBuild(t *testing.T) {
	for _, version := range []int{firstVersion, 19} {
		dir := t.TempDir()
		path := filepath.Join(dir, "database.sqlite")
		db := openRaw(t, path)
		if _, err := db.Exec(fmt.Sprintf(`CREATE TABLE prompts (title TEXT); INSERT INTO prompts VALUES ('keeper'); PRAGMA user_version = %d`, version)); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
			t.Fatalf("got %v", err)
		}
		if v := scan[int](t, db, `PRAGMA user_version`); v != version || len(backups(t, path)) != 0 {
			t.Errorf("version %d, backups %v", v, backups(t, path))
		}
		if s := scan[string](t, db, `SELECT title FROM prompts`); s != "keeper" {
			t.Error("prompt gone")
		}
		r, err := Examine(dir, func(string) bool { return true })
		if err != nil || len(r.Problems) != 1 || !strings.Contains(r.Problems[0], "before its first version") {
			t.Errorf("doctor: %+v %v", r, err)
		}
	}
}

func TestUpgradeKeepsDataAndBackup(t *testing.T) {
	db, path := oldest(t)
	steps := []string{
		`ALTER TABLE prompts ADD COLUMN mood TEXT NOT NULL DEFAULT 'calm'`,
		// A rebuilt parent table: with foreign keys on, the DROP would
		// cascade and delete the prompt.
		`CREATE TABLE f2 (id INTEGER PRIMARY KEY, parent_id INTEGER, position INTEGER, name TEXT, created_at TEXT, updated_at TEXT);
		 INSERT INTO f2 SELECT * FROM folders; DROP TABLE folders; ALTER TABLE f2 RENAME TO folders`,
	}
	if err := initSchema(db, path, schema, steps); err != nil {
		t.Fatal(err)
	}
	if v := scan[int](t, db, `PRAGMA user_version`); v != firstVersion+2 {
		t.Errorf("version %d", v)
	}
	if s := scan[string](t, db, `SELECT p.title || ' ' || p.mood || ' ' || f.name FROM prompts p JOIN folders f ON f.id = p.folder_id`); s != "keeper calm Comic" {
		t.Errorf("data %q", s)
	}
	if v := scan[int](t, db, `PRAGMA foreign_keys`); v != 1 {
		t.Error("foreign keys left off")
	}
	b := backups(t, path)
	if len(b) != 1 {
		t.Fatalf("backups %v", b)
	}
	if fi, _ := os.Stat(b[0]); fi.Mode().Perm() != 0o600 {
		t.Errorf("backup mode %v", fi.Mode())
	}
	bak := openRaw(t, b[0])
	if v := scan[int](t, bak, `PRAGMA user_version`); v != firstVersion {
		t.Errorf("backup version %d", v)
	}
	if s := scan[string](t, bak, `SELECT title FROM prompts`); s != "keeper" {
		t.Errorf("backup data %q", s)
	}
	// Up to date: nothing to do, no second backup.
	if err := initSchema(db, path, schema, steps); err != nil || len(backups(t, path)) != 1 {
		t.Errorf("second open: %v, backups %v", err, backups(t, path))
	}
}

// A step that fails, or leaves rows pointing nowhere, changes nothing.
func TestUpgradeFailureRollsBack(t *testing.T) {
	for name, bad := range map[string]string{
		"error":    `SELECT * FROM nowhere`,
		"dangling": `DELETE FROM folders`,
	} {
		t.Run(name, func(t *testing.T) {
			db, path := oldest(t)
			err := initSchema(db, path, schema, []string{`ALTER TABLE prompts ADD COLUMN mood TEXT`, bad})
			if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
				t.Fatalf("got %v", err)
			}
			if v := scan[int](t, db, `PRAGMA user_version`); v != firstVersion {
				t.Errorf("version %d", v)
			}
			if n := scan[int](t, db, `SELECT count(*) FROM pragma_table_info('prompts') WHERE name = 'mood'`); n != 0 {
				t.Error("the first step stayed")
			}
			if n := scan[int](t, db, `SELECT count(*) FROM folders`); n != 1 {
				t.Error("folder gone")
			}
		})
	}
}

// Copies made before 3 get a note of what they are copies of, stitched videos one of their parts; uploads none.
func TestUpgradeOrigins(t *testing.T) {
	db, path := oldest(t)
	if err := initSchema(db, path, schema, upgrades[:1]); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO drips (id, uuid, prompt_id, prompt_revision_id, created_at, file, media, preset_name, endpoint, model, prompt, size, seed, request)
			VALUES (5, 'u5', 7, 1, 'x', 'f', 'video', 'LTX', 'e', 'm', 'a lighthouse', '704x448', 42, '{}')`,
		`INSERT INTO drips (id, uuid, prompt_id, prompt_revision_id, created_at, file, origin, source_drip_id, preset_name, endpoint, model, prompt, size, seed, request)
			VALUES (6, 'u6', 7, 1, 'x', 'f', 'start', 5, '', '', '', '', '704x448', 0, '{}')`,
		`INSERT INTO archives (id, folder_id, position, created_at, updated_at) VALUES (1, 1, 0, 'x', 'x')`,
		`INSERT INTO archive_files (id, archive_id, position, uuid, file, name, media, width, height, source_drip_id, created_at, settingsjson) VALUES
			(1, 1, 0, 'a1', 'f1', 'one', 'video', 8, 8, 5, 'x', '{}'), (2, 1, 1, 'a2', 'f2', 'up', 'image', 8, 8, NULL, 'x', '{}'),
			(3, 1, 2, 'a3', 'f3', 'film', 'video', 8, 8, NULL, 'x', '{"stitch":[{"id":1,"name":"one","from":1,"to":45},{"id":99,"name":"gone","from":3,"to":49}]}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := initSchema(db, path, schema, upgrades); err != nil {
		t.Fatal(err)
	}
	st := &Store{DB: db}
	one, err := st.ArchiveFile(1)
	if err != nil {
		t.Fatal(err)
	}
	want := Origin{Drip: 5, UUID: "u5", Media: "video", Prompt: 7, Revision: 1, Rev: 1, Made: "generate", Seed: 42}
	if one.Origin() == nil || *one.Origin() != want {
		t.Errorf("origin %+v", one.Origin())
	}
	if up, _ := st.ArchiveFile(2); up.Origin() != nil || up.Lineage.Stitch != nil {
		t.Errorf("upload %+v", up)
	}
	if start, _ := st.Image(6); !start.Use().First || start.Lineage.Origin == nil || *start.Lineage.Origin != want {
		t.Errorf("start image %+v", start.Lineage)
	}
	film, _ := st.ArchiveFile(3)
	if p := film.Stitch(); len(p) != 2 || p[0].ID != 1 || p[0].To != 45 || p[0].Origin == nil || *p[0].Origin != want || p[0].Parts != nil || p[0].UUID != "a1" || p[1].ID != 99 || p[1].Origin != nil {
		t.Errorf("parts %+v", p)
	}
	// Names can be words of a prompt: none in it.
	if n := scan[int](t, db, `SELECT count(*) FROM archive_files WHERE lineagejson || settingsjson LIKE '%name%' OR lineagejson || settingsjson LIKE '%gone%'`); n != 0 {
		t.Errorf("%d with names", n)
	}
}
