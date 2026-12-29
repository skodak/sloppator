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
//go:embed testdata/schema-v6.sql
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

// structure describes tables, indexes, triggers and what is unique independently of how the SQL that
// made them was written.
func structure(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	rows, err := db.Query(`
		SELECT m.name, 'column ' || c.name || ' ' || c.type || ' ' || c."notnull" || ' ' || ifnull(c.dflt_value, '-') || ' ' || c.pk
			FROM sqlite_master m, pragma_table_xinfo(m.name) c WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%'
		UNION ALL SELECT m.name, 'ref ' || f."from" || ' ' || f."table" || ' ' || ifnull(f."to", '') || ' ' || f.on_delete
			FROM sqlite_master m, pragma_foreign_key_list(m.name) f WHERE m.type = 'table'
		UNION ALL SELECT tbl_name, 'trigger ' || name || ' ' || replace(sql, '"', '') FROM sqlite_master WHERE type = 'trigger'
		UNION ALL SELECT m.name, 'unique ' || (SELECT group_concat(k.name) FROM pragma_index_info(u.name) k)
			FROM sqlite_master m, pragma_index_list(m.name) u WHERE m.type = 'table' AND u."unique"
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

// A stash of a private build has a version before the first, or one that is ours too by now, but not our
// mark: it is refused and left alone.
func TestOldBuild(t *testing.T) {
	for version, mark := range map[int]int{firstVersion: 0, 19: 0, firstVersion - 1: appID} {
		dir := t.TempDir()
		path := filepath.Join(dir, "database.sqlite")
		db := openRaw(t, path)
		if _, err := db.Exec(fmt.Sprintf(`CREATE TABLE prompts (title TEXT); INSERT INTO prompts VALUES ('keeper'); PRAGMA application_id = %d; PRAGMA user_version = %d`, mark, version)); err != nil {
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

// Before there were sources, start images were drips of a revision 0. The upgrade moves them with their files.
func TestUpgradeToSources(t *testing.T) {
	db, path := oldest(t)
	dir := filepath.Dir(path)
	put := func(name string) {
		t.Helper()
		f := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(f), 0o700)
		data := grayPNG(t, 64, 32, 3)
		if err := writeFiles(f, data, []byte("thumb of "+name), nil); err != nil {
			t.Fatal(err)
		}
	}
	uuid := func(n int) string { return fmt.Sprintf("01a2a5c9-7581-7d9f-8a0c-%012d", n) }
	drip := func(id, prompt, rev int, origin, media, settings string, from any) {
		t.Helper()
		ext := map[string]string{"image": "png", "video": "mp4"}[media]
		if _, err := db.Exec(`INSERT INTO drips (id, uuid, prompt_id, prompt_revision_id, origin, source_drip_id, created_at, file, media, settingsjson, preset_name, endpoint, model, prompt, size, seed, request)
			VALUES (?, ?, ?, ?, ?, ?, 'x', ?, ?, ?, '', '', '', '', '64x32', 5, '{}')`, id, uuid(id), prompt, rev, origin, from,
			fmt.Sprintf("prompts/%d/%s.%s", prompt, uuid(id), ext), media, settings); err != nil {
			t.Fatal(err)
		}
		if media == "image" {
			put(fmt.Sprintf("prompts/%d/%s.png", prompt, uuid(id)))
		}
	}
	for _, q := range []string{
		`INSERT INTO prompts (id, folder_id, position, title, kind, media, created_at, updated_at) VALUES (8, 1, 1, 'Hat', 'edit', 'image', 'x', 'x'),
			(9, 1, 2, '', 'generate', 'video', 'x', 'x'), (10, 1, 3, '', 'edit', 'image', 'x', 'x')`,
		`INSERT INTO prompt_revisions (id, prompt_id, number, text, source, note, created_at) VALUES
			(20, 8, 0, '', 'edit', 'photo.png', 'x'), (21, 8, 1, 'a hat', 'edit', '', 'x'),
			(22, 9, 0, '', 'edit', 'a frame of a video', 'x'), (23, 9, 1, 'it runs', 'edit', '', 'x'), (24, 10, 0, '', 'edit', 'copy of image #30', 'x')`,
		`INSERT INTO search (kind, ref_id, text) VALUES ('note', 20, 'photo.png'), ('note', 22, 'a frame of a video'),
			('revision', 1, 'x'), ('revision', 21, 'x'), ('revision', 23, 'x'), ('folder', 1, 'Comic')`,
		`UPDATE prompts SET proposal_base = 20 WHERE id = 8`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	drip(30, 7, 1, "generate", "image", "{}", nil)
	drip(31, 8, 20, "start", "image", `{"first":false,"last":false}`, nil)
	drip(32, 8, 21, "edit", "image", "{}", 31)
	drip(33, 9, 23, "generate", "video", "{}", nil)
	drip(34, 9, 22, "start", "image", `{"first":true,"last":false,"at":40}`, 33) // before there was a lineage
	drip(35, 9, 22, "start", "image", `{"first":false,"last":true,"off":true}`, nil)
	drip(36, 9, 23, "generate", "video", "{}", 34)
	drip(37, 10, 24, "start", "image", "{}", 30)
	os.Remove(filepath.Join(dir, "prompts/10", uuid(37)+".png")) // was missing already
	for _, q := range []string{
		`UPDATE prompts SET base_drip_id = 32 WHERE id = 8`,
		`INSERT INTO flags (drip_id, position) VALUES (31, 0), (32, 1)`,
		`INSERT INTO jobs (group_id, lane, position, prompt_id, params, created_at) VALUES
			(1, 'background', 1, 9, '{"revision_id":23,"source_drip_id":34,"last_drip_id":35,"picture_drip_ids":[34,35]}', 'x'),
			(2, 'background', 2, 8, '{"origin":"edit","revision_id":21,"source_drip_id":32}', 'x'),
			(3, 'chat', 3, 8, '{"task":"write","edit":true,"drip_id":31}', 'x')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	// Where the files cannot be copied nothing changes, and it can be done again.
	block := filepath.Join(dir, "sources")
	os.WriteFile(block, nil, 0o600)
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "prompts/8", uuid(31)+".png")); err != nil {
		t.Fatal(err)
	}
	os.Remove(block)

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	all, err := st.Sources(8)
	if err != nil || len(all) != 2 || all[0].ID != 31 || all[0].Name != "photo.png" || all[0].Size() != "64x32" || all[0].Used() {
		t.Fatalf("%+v %v", all, err)
	}
	// The result that the edits went on from: a copy, under an id no drip had.
	if x := all[1]; x.ID != 38 || !x.Used() || x.Name != "Hat rev1" || x.Lineage.Origin == nil || x.Lineage.Origin.Drip != 32 || x.UUID == uuid(32) || !there(st, x.File) || !there(st, ThumbFile(x.File)) {
		t.Errorf("%+v", x)
	}
	if !there(st, all[0].File) || !there(st, "prompts/8/"+uuid(32)+".png") || there(st, "prompts/8/"+uuid(31)+".png") || there(st, "prompts/8/"+uuid(31)+".thumb.jpg") {
		t.Error("wrong files")
	}
	all, _ = st.Sources(9)
	if len(all) != 2 || all.First().ID != 34 || all.Last() != nil || all[1].Used() || all[0].Lineage.At != 40 {
		t.Fatalf("%+v", all)
	}
	if id, at := all[0].OriginOf().Frame(); id != 33 || at != 40 {
		t.Errorf("goes on from %d at %d", id, at)
	}
	if all, _ = st.Sources(10); len(all) != 1 || all.First() == nil || all[0].Lineage.Origin.Drip != 30 {
		t.Errorf("%+v", all)
	}
	for id, src := range map[int64]int64{32: 31, 36: 34} {
		if img, err := st.Image(id); err != nil || img.SourceID.Int64 != src || img.SourceImageID.Valid {
			t.Errorf("%+v %v", img, err)
		}
	}
	jobs, _ := st.QueuedJobs()
	for i, want := range []string{`{"task":"write","edit":true,"source_id":31}`, `{"revision_id":23,"source_id":34,"last_source_id":35,"picture_source_ids":[34,35]}`,
		`{"origin":"edit","revision_id":21,"source_drip_id":32}`} {
		if string(jobs[i].Params) != want {
			t.Errorf("job %s, want %s", jobs[i].Params, want)
		}
	}
	if fl, _ := st.Flagged(); len(fl) != 1 {
		t.Errorf("%d flags", len(fl))
	}
	if res, _ := st.Search("photo", 9); len(res.Prompts) != 1 || res.Prompts[0].ID != 8 {
		t.Errorf("search %+v", res)
	}
	if ps, _ := st.PromptsBeginningWith(30); len(ps) != 1 || ps[0].ID != 10 {
		t.Errorf("%+v", ps)
	}
	x, err := st.AddSource(9, grayPNG(t, 8, 8, 1), "", 0, Lineage{})
	if err != nil || x.ID != 39 {
		t.Errorf("new one %d %v", x.ID, err)
	}
	r, err := Examine(dir, func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range r.Problems { // the videos have no files here
		if !strings.Contains(p, ".mp4") && !strings.Contains(p, "sources/10/") {
			t.Error(p)
		}
	}
}

func TestUpgradeSongs(t *testing.T) {
	db, path := oldest(t)
	for _, q := range []string{
		`INSERT INTO prompts (id, folder_id, position, media, draft_text, draft_lyrics, created_at, updated_at) VALUES (8, 1, 1, 'music', NULL, NULL, 'x', 'x'),
			(9, 1, 2, 'music', 'polka', NULL, 'x', 'x')`,
		`INSERT INTO prompt_revisions (id, prompt_id, number, text, lyrics, source, note, created_at) VALUES
			(20, 8, 1, 'country', char(10) || '[verse]' || char(10) || 'The lid ', 'edit', '', 'x'), (21, 8, 2, 'waltz', '', 'edit', '', 'x'), (22, 9, 1, 'tango', '[verse]', 'edit', '', 'x')`,
		`INSERT INTO search (kind, ref_id, text) VALUES ('revision', 20, 'country lid'), ('revision', 21, 'waltz'), ('revision', 22, 'tango')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	st, err := Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	vs, _ := st.Revisions(8)
	p, _ := st.Prompt(9)
	if len(vs) != 2 || vs[0].Text != "waltz" || vs[1].Text != "country\n\n[verse]\nThe lid " || p.DraftText.String != "polka\n\n[verse]" {
		t.Errorf("%+v %+v", vs, p)
	}
	if res, _ := st.Search("verse", 9); len(res.Prompts) != 2 {
		t.Errorf("search %+v", res)
	}
}

// Version 10 had marks for each kind of model: begins, ends, sound, not off.
func TestUpgradeMarks(t *testing.T) {
	db, path := oldest(t)
	if err := initSchema(db, path, schema, upgrades[:4]); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	uuid := func(n int) string { return fmt.Sprintf("01a2a5c9-7581-7d9f-8a0c-%012d", n) }
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(q, err)
		}
	}
	exec(`INSERT INTO prompt_revisions (id, prompt_id, number, text, source, created_at) VALUES (50, 7, 2, 'x', 'edit', 'x')`)
	exec(`INSERT INTO search (kind, ref_id, text) VALUES ('revision', 1, 'x'), ('revision', 50, 'x'), ('folder', 1, 'Comic')`)
	id := 100
	type old struct{ media, use string }
	prompt := func(n int, media string, sources ...old) {
		t.Helper()
		exec(`INSERT INTO prompts (id, folder_id, position, media, created_at, updated_at) VALUES (?, 1, ?, ?, 'x', 'x')`, n, n, media)
		for i, s := range sources {
			id++
			ext := map[string]string{"image": ".png", "video": ".mp4"}[s.media]
			if ext == "" {
				ext = ".flac"
			}
			file := fmt.Sprintf("sources/%d/%s%s", n, uuid(id), ext)
			exec(`INSERT INTO sources (id, prompt_id, position, media, uuid, file, name, width, height, created_at, usejson, lineagejson)
				VALUES (?, ?, ?, ?, ?, ?, ?, 8, 8, 'x', ?, '{"origin":{"drip":3,"uuid":"o","media":"image"}}')`, id, n, i, s.media, uuid(id), file, fmt.Sprint("n", id), s.use)
			exec(`INSERT INTO search (kind, ref_id, text) VALUES ('source', ?, ?)`, id, fmt.Sprint("n", id))
			os.MkdirAll(filepath.Join(dir, "sources", fmt.Sprint(n)), 0o700)
			var played []byte
			if ext != ".png" {
				played = []byte("played")
			}
			if err := writeFiles(filepath.Join(dir, file), grayPNG(t, 8, 8, 1), []byte("thumb"), played); err != nil {
				t.Fatal(err)
			}
			if ext == ".mp4" {
				os.WriteFile(FrameFile(filepath.Join(dir, file), 9), []byte("frame"), 0o600)
			}
		}
	}
	drip := func(n, prompt int, request string) {
		t.Helper()
		exec(`INSERT INTO drips (id, uuid, prompt_id, prompt_revision_id, origin, created_at, file, media, preset_name, endpoint, model, prompt, size, seed, request, lineagejson)
			VALUES (?, ?, ?, 50, 'generate', 'x', '', 'video', '', '', '', '', '8x8', 5, ?, '{"with":[{"drip":1,"as":"audio"}]}')`, n, uuid(n), prompt, request)
	}
	const none, first, last = `{"first":false,"last":false}`, `{"first":true,"last":false}`, `{"first":false,"last":true}`
	prompt(10, "image", old{"image", first}, old{"image", none}, old{"video", `{"first":true,"frame":9}`})
	prompt(11, "video", old{"image", last}, old{"speech", `{"sound":true}`}, old{"image", first})                                // swapped
	prompt(12, "video", old{"image", none}, old{"image", last})                                                                  // an end alone
	prompt(13, "video", old{"video", `{"first":true,"last":true,"sound":true,"frame":9}`}, old{"image", none})                   // all three
	prompt(14, "video", old{"image", `{"off":true,"first":true}`}, old{"video", last}, old{"video", `{"as":"frame","frame":9}`}, // 14: followed
		old{"video", `{"as":"audio"}`}, old{"audio", none})
	prompt(15, "video", old{"image", none}, old{"image", first}) // followed once, but the job that waits does not
	prompt(16, "speech", old{"speech", first}, old{"video", none})
	drip(1, 11, `{"first_frame_image":{"source_id":106},"last_frame_image":{"source_id":104}}`)
	drip(2, 12, `{"last_frame_image":{"source_id":999}}`)
	drip(3, 13, `{"first_frame_image":{"source_id":109,"frame":9},"last_frame_image":{"source_id":109,"frame":9}}`)
	drip(4, 14, `{"ref_images":[{"source_id":113,"frame":9}]}`)
	drip(5, 15, `{"ref_images":[{"source_id":116}]}`)
	exec(`INSERT INTO jobs (group_id, lane, position, prompt_id, params, state, created_at) VALUES (1, 'background', 1, 15, '{"source_id":117}', 'queued', 'x')`)
	db.Close()

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for n, want := range map[int64]string{
		10: "101 picture, 102 , 103 picture 9",
		11: "106 picture, 105 sound, 104 picture",
		12: "107 , empty picture, 108 picture",
		13: "109 picture 9, copy picture 9, copy sound 9, 110 ",
		14: "111 , 112 video, 113 picture 9, 114 sound, 115 sound",
		15: "116 , 117 picture",
		16: "118 sound, 119 ",
	} {
		all, err := st.Sources(PartID(n))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for i, x := range all {
			name := fmt.Sprint(x.ID)
			if x.Empty() {
				name = "empty"
			} else if x.ID > 119 {
				name = "copy"
				if x.Name != all[0].Name || !there(st, x.File) || !there(st, FrameFile(x.File, 9)) || !there(st, ThumbFile(x.File)) || x.Lineage.Origin == nil {
					t.Errorf("%+v", x)
				}
			}
			if name += " " + x.Use.As; x.Use.Frame != 0 {
				name += fmt.Sprint(" ", x.Use.Frame)
			}
			if x.Position != i {
				t.Errorf("place %d of %d", x.Position, i)
			}
			got = append(got, name)
		}
		if s := strings.Join(got, ", "); s != want {
			t.Errorf("%d: %s\nwant %s", n, s, want)
		}
	}
	// What a video ends with, where it is known.
	for id, ends := range map[int64]bool{1: true, 2: false, 3: false, 4: false} {
		img, err := st.Image(id)
		if err != nil {
			t.Fatal(err)
		}
		if l := img.Lineage; ends != (len(l.With) == 2) || len(l.With) == 0 {
			t.Errorf("%d: %+v", id, l)
		} else if ends && (!l.With[1].End || l.With[1].Drip != 104 || l.With[1].UUID != uuid(104) || l.With[1].From.Drip != 3 || l.Of(104) == nil) {
			t.Errorf("%+v", l.With[1])
		}
	}
	if r, err := Examine(dir, func(string) bool { return true }); err != nil || len(r.Problems) != 0 {
		t.Errorf("%+v %v", r, err)
	}
}

// The marks of now are those of the current revision or of the unsaved text; older revisions have what their last result was made from.
func TestUpgradeSelections(t *testing.T) {
	db, path := oldest(t)
	if err := initSchema(db, path, schema, upgrades[:5]); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(q, err)
		}
	}
	drip := func(id, revision int, origin, request, lineage string) {
		t.Helper()
		exec(`INSERT INTO drips (id, uuid, prompt_id, prompt_revision_id, origin, created_at, file, media, preset_name, endpoint, model, prompt, size, seed, request, lineagejson)
			VALUES (?1, 'u' || ?1, 10, ?2, ?3, 'x', '', 'image', '', '', '', '', '8x8', 5, ?4, ?5)`, id, revision, origin, request, lineage)
	}
	for i, draft := range []any{"unsaved", nil} {
		exec(`INSERT INTO prompts (id, folder_id, position, media, draft_text, created_at, updated_at) VALUES (?, 1, 0, 'image', ?, 'x', 'x')`, 10+i, draft)
	}
	for n := 1; n <= 4; n++ {
		exec(`INSERT INTO prompt_revisions (id, prompt_id, number, text, source, created_at) VALUES (?, 10, ?, 'x', 'edit', 'x')`, 60+n, n)
	}
	exec(`INSERT INTO prompt_revisions (id, prompt_id, number, text, source, created_at) VALUES (70, 11, 1, 'x', 'edit', 'x')`)
	for id, use := range map[int]string{100: `{"as":"picture"}`, 101: `{}`, 102: `{"as":"picture","frame":7}`, 103: `{"frame":7}`} {
		media := "image"
		if id > 101 {
			media = "video"
		}
		exec(`INSERT INTO sources (id, prompt_id, position, media, uuid, file, created_at, usejson, lineagejson) VALUES (?1, iif(?1 > 101, 11, 10), ?1, ?2, 's' || ?1, '', 'x', ?3, '{"at":4}')`, id, media, use)
	}
	const gone = `{"origin":{"drip":101,"uuid":"s101","media":"image","made":"start"},"with":[{"drip":90,"uuid":"s90","media":"video","made":"start","at":3,"from":{"drip":1,"uuid":"o","made":"generate"}}]}`
	drip(1, 61, "edit", `{"image":{"source_id":100}}`, `{}`)
	drip(2, 61, "edit", `{"image":{"source_id":101},"ref_images":[{"source_id":90,"frame":3},{"source_id":91}]}`, gone)
	drip(3, 61, "redraw", `{"image":{"drip_id":2}}`, `{}`)
	drip(4, 62, "generate", `{"prompt":"x"}`, `{}`)
	drip(5, 63, "redraw", `{"image":{"drip_id":2}}`, `{}`)
	db.Close()

	st, err := Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for id, want := range map[int64]string{61: "101 s101 picture 0 4, 90 s90 picture 3 0 from 1, 91 gone picture 0 0", 62: "", 63: "?", 64: "?", 70: "102 s102 picture 7 4"} {
		v, err := st.Revision(id)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range v.Uses {
			s := fmt.Sprint(e.Slot, " ", e.UUID, " ", e.As, " ", e.Frame, " ", e.Lineage.At)
			if o := e.Lineage.Origin; o != nil {
				s += fmt.Sprint(" from ", o.Drip)
			}
			if got = append(got, s); e.Source != e.Slot {
				t.Errorf("%+v", e)
			}
		}
		s := strings.Join(got, ", ")
		if !v.Known {
			s = "?"
		}
		if s != want {
			t.Errorf("%d: %s\nwant %s", id, s, want)
		}
	}
	if x, err := st.Source(103); err != nil || x.Slot != 103 {
		t.Error(x, err)
	}
	if p, _ := st.Prompt(11); p.Dirty() {
		t.Error("unsaved after the upgrade")
	}
	// Each prompt became one part, with everything.
	if p, err := st.Prompt(10); err != nil || p.Part != 10 || p.Parts != 1 || p.DraftText.String != "unsaved" {
		t.Errorf("%+v %v", p, err)
	}
	if l, err := st.Revisions(10); err != nil || len(l) != 4 || l[0].Label() != "rev4" {
		t.Errorf("%+v %v", l, err)
	}
	if n := one(st, `SELECT count(*) FROM drips`); n != 5 {
		t.Errorf("%d images left", n)
	}
	if v, err := st.AddRevision(11, "y", "edit", ""); err != nil || v.ID != 71 || v.Number != 2 {
		t.Errorf("%+v %v", v, err)
	}
	if all, err := st.Sources(11); err != nil || len(all) != 2 || all[0].Use != (Use{As: AsPicture, Frame: 7}) || all[1].Use != (Use{Frame: 7}) {
		t.Errorf("%+v %v", all, err)
	}
}

func one(st *Store, query string) (n int) {
	_ = st.DB.QueryRow(query).Scan(&n)
	return n
}
