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

// The schema of firstVersion, frozen: every upgrade path starts here.
//
//go:embed testdata/schema-v13.sql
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

// oldest makes a database of firstVersion with a folder, a prompt and a text version.
func oldest(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "database.sqlite")
	db := openRaw(t, path)
	for _, q := range []string{firstSchema, fmt.Sprintf(`PRAGMA user_version = %d`, firstVersion),
		`INSERT INTO folders (id, position, name, created_at, updated_at) VALUES (1, 0, 'Comic', 'x', 'x')`,
		`INSERT INTO prompts (id, folder_id, position, title, created_at, updated_at) VALUES (7, 1, 0, 'keeper', 'x', 'x')`,
		`INSERT INTO prompt_versions (prompt_id, number, text, source, created_at) VALUES (7, 1, 'a lighthouse', 'edit', 'x')`,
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

// A database from before the first version is refused and left alone.
func TestTooOld(t *testing.T) {
	db, path := oldest(t)
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, firstVersion-1)); err != nil {
		t.Fatal(err)
	}
	err := initSchema(db, path, schema, upgrades)
	if err == nil || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("got %v", err)
	}
	if v := scan[int](t, db, `PRAGMA user_version`); v != firstVersion-1 || len(backups(t, path)) != 0 {
		t.Errorf("version %d, backups %v", v, backups(t, path))
	}
	if n := scan[int](t, db, `SELECT count(*) FROM prompts`); n != 1 {
		t.Error("prompt gone")
	}
}

func TestUpgradeKeepsDataAndBackup(t *testing.T) {
	db, path := oldest(t)
	steps := []string{
		`ALTER TABLE prompts ADD COLUMN mood TEXT NOT NULL DEFAULT 'calm'`,
		// A rebuilt parent table: with foreign keys on, the DROP would
		// cascade and delete the prompt.
		`CREATE TABLE f2 (id INTEGER PRIMARY KEY, parent_id INTEGER, position INTEGER, name TEXT, config_name TEXT, created_at TEXT, updated_at TEXT);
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

// Step 14 rebuilds images: all of it stays, with what points at it, and any origin fits.
func TestUpgradeOrigins(t *testing.T) {
	db, path := oldest(t)
	for _, q := range []string{
		`INSERT INTO jobs (id, group_id, lane, position, prompt_id, params, created_at) VALUES
			(1, 1, 'priority', 1, 7, '{"origin":"upscale","size":"8x8"}', 'x'), (2, 2, 'priority', 2, 7, '{"origin":"replay"}', 'x'),
			(3, 3, 'priority', 3, 7, '{"version_id":1}', 'x'), (4, 4, 'chat', 4, 7, '{"origin":"replay"}', 'x')`,
		`INSERT INTO images (id, uuid, prompt_id, prompt_version_id, job_id, origin, source_image_id, created_at, file, config_name, endpoint, model,
			prompt, negative_prompt, size, seed, steps, guidance_scale, loras, request, duration_ms, favorite, seen, viewed_at) VALUES
			(1, 'a', 7, 1, NULL, 'generate', NULL, 'x', 'fa', 'c', 'e', 'm', 'p', '', '8x8', 5, 0, NULL, '[]', '{}', 0, 0, 0, NULL),
			(2, 'b', 7, 1, 1, 'upscale', 1, 'y', 'fb', 'c2', 'e2', 'm2', 'line' || char(10) || 'two', 'neg', '9x9', 6, 4, 1.5, '[{"path":"/l","scale":1}]', '{"a":1}', 77, 1, 1, 'v'),
			(3, 'c', 7, 1, 2, 'replay', 2, 'x', 'fc', 'c', 'e', 'm', 'p', '', '8x8', 5, 0, NULL, '[]', '{}', 0, 0, 0, NULL)`,
		`INSERT INTO flags VALUES (2, 1)`, `UPDATE prompts SET base_image_id = 2`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	all := `SELECT group_concat(concat_ws('|', id, uuid, prompt_id, prompt_version_id, ifnull(job_id, '-'), ifnull(source_image_id, '-'), created_at, file, config_name,
		endpoint, model, prompt, negative_prompt, size, seed, steps, ifnull(guidance_scale, '-'), loras, request, duration_ms, favorite, seen, ifnull(viewed_at, '-')), ';') FROM images`
	before := scan[string](t, db, all)
	if err := initSchema(db, path, schema, upgrades[:1]); err != nil {
		t.Fatal(err)
	}
	if after := scan[string](t, db, all); after != before || !strings.Contains(after, "line\ntwo") {
		t.Errorf("before %q\nafter  %q", before, after)
	}
	if s := scan[string](t, db, `SELECT group_concat(origin) FROM (SELECT origin FROM images ORDER BY id)`); s != "generate,redraw,regenerate" {
		t.Error(s)
	}
	if s := scan[string](t, db, `SELECT group_concat(ifnull(json_extract(params, '$.origin'), '-') || ifnull(json_extract(params, '$.size'), '')) FROM (SELECT params FROM jobs ORDER BY id)`); s != "redraw8x8,regenerate,-,replay" {
		t.Error(s)
	}
	if n := scan[int](t, db, `SELECT count(*) FROM flags JOIN images i ON i.id = image_id JOIN prompts p ON p.base_image_id = i.id`); n != 1 {
		t.Error("the flag or the next start image is gone")
	}
	if _, err := db.Exec(`UPDATE images SET origin = 'video' WHERE id = 1; DELETE FROM images WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if n := scan[int](t, db, `SELECT count(*) FROM flags`); n != 0 { // the references still work
		t.Error("the flag of a deleted image stayed")
	}
}

// Step 15 renames versions to revisions: in the tables, the waiting jobs and the search.
func TestUpgradeRevisions(t *testing.T) {
	db, path := oldest(t)
	for _, q := range []string{
		`INSERT INTO jobs (id, group_id, lane, position, prompt_id, params, created_at) VALUES
			(1, 1, 'priority', 1, 7, '{"version_id":1,"size":"8x8"}', 'x'), (2, 2, 'priority', 2, 7, '{"origin":"upscale"}', 'x'), (3, 3, 'chat', 3, 7, '{"version_id":1}', 'x')`,
		`INSERT INTO images (id, uuid, prompt_id, prompt_version_id, created_at, file, config_name, endpoint, model, prompt, size, seed, request)
			VALUES (1, 'a', 7, 1, 'x', 'f', 'c', 'e', 'm', 'p', '8x8', 5, '{}')`,
		`INSERT INTO asks (kind, task, request, base_text, answer, model, outcome, version_id, asked_at, answered_at)
			VALUES ('generate', 'improve', 'r', 'b', 'a', 'm', 'accepted', 1, 'x', 'x')`,
		`INSERT INTO search (kind, ref_id, text) VALUES ('version', 1, 'a lighthouse'), ('note', 1, 'a version')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := initSchema(db, path, schema, upgrades); err != nil {
		t.Fatal(err)
	}
	if s := scan[string](t, db, `SELECT group_concat(params, ' ') FROM (SELECT params FROM jobs ORDER BY id)`); s != `{"size":"8x8","revision_id":1} {"origin":"redraw"} {"version_id":1}` {
		t.Error(s)
	}
	if s := scan[string](t, db, `SELECT group_concat(kind || ':' || text) FROM (SELECT kind, text FROM search ORDER BY rowid)`); s != "revision:a lighthouse,note:a version" {
		t.Error(s)
	}
	if s := scan[string](t, db, `SELECT kind FROM search WHERE search MATCH 'lighthouse'`); s != "revision" {
		t.Error(s)
	}
	if n := scan[int](t, db, `SELECT count(*) FROM asks a JOIN prompt_revisions r ON r.id = a.revision_id JOIN images i ON i.prompt_revision_id = r.id`); n != 1 {
		t.Error("the links to the revision are gone")
	}
	if _, err := db.Exec(`DELETE FROM prompt_revisions`); err != nil {
		t.Fatal(err)
	}
	if n := scan[int](t, db, `SELECT count(*) FROM images`); n != 0 { // the references follow the new name
		t.Error("the image of a deleted revision stayed")
	}
}

// Step 16 renames configs to presets.
func TestUpgradePresets(t *testing.T) {
	db, path := oldest(t)
	for _, q := range []string{
		`UPDATE folders SET config_name = 'draft'`,
		`UPDATE prompts SET config_name = 'final'`,
		`INSERT INTO jobs (id, group_id, lane, position, prompt_id, params, created_at) VALUES
			(1, 1, 'priority', 1, 7, '{"version_id":1,"config_name":"final"}', 'x'), (2, 2, 'priority', 2, 7, '{"origin":"replay"}', 'x')`,
		`INSERT INTO images (id, uuid, prompt_id, prompt_version_id, created_at, file, config_name, endpoint, model, prompt, size, seed, request)
			VALUES (1, 'a', 7, 1, 'x', 'f', 'old one', 'e', 'm', 'p', '8x8', 5, '{}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := initSchema(db, path, schema, upgrades); err != nil {
		t.Fatal(err)
	}
	if s := scan[string](t, db, `SELECT f.preset_name || ',' || p.preset_name || ',' || i.preset_name FROM folders f, prompts p, images i`); s != "draft,final,old one" {
		t.Error(s)
	}
	if s := scan[string](t, db, `SELECT group_concat(params, ' ') FROM (SELECT params FROM jobs ORDER BY id)`); s != `{"revision_id":1,"preset_name":"final"} {"origin":"regenerate"}` {
		t.Error(s)
	}
}

// Step 17: chats of before talk as the default.
func TestUpgradePersonality(t *testing.T) {
	db, path := oldest(t)
	if _, err := db.Exec(`INSERT INTO chats (id, title, created_at, updated_at) VALUES (3, 'Hi', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := initSchema(db, path, schema, upgrades); err != nil {
		t.Fatal(err)
	}
	if s := scan[string](t, db, `SELECT title || '|' || personality FROM chats`); s != "Hi|" {
		t.Error(s)
	}
}

// Step 19: what the chats show stays.
func TestUpgradeChatPrompts(t *testing.T) {
	db, path := oldest(t)
	if err := initSchema(db, path, schema, upgrades[:18-firstVersion]); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO folders (id, name, position, created_at, updated_at) VALUES (900, 'x', 9, 'x', 'x')`,
		`INSERT INTO prompts (id, folder_id, position, created_at, updated_at) VALUES (901, 900, 0, 'x', 'x')`,
		`INSERT INTO chats (id, created_at, updated_at) VALUES (3, 'x', 'x')`,
		`INSERT INTO chat_messages (id, chat_id, role, text, created_at) VALUES (4, 3, 'assistant', 'x', 'x')`,
		`INSERT INTO chat_prompts (prompt_id, message_id, block) VALUES (901, 4, 2)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	if err := initSchema(db, path, schema, upgrades); err != nil {
		t.Fatal(err)
	}
	if s := scan[string](t, db, `SELECT message_id || ',' || block || ',' || prompt_id FROM chat_prompts`); s != "4,2,901" {
		t.Error(s)
	}
}
