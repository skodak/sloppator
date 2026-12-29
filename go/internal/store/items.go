package store

import (
	"encoding/json"
	"math"
)

// Items are some items of folders, as picked on the page of a folder.
type Items struct {
	Prompts     []int64 `json:"p,omitempty"`
	Collections []int64 `json:"c,omitempty"`
	Archives    []int64 `json:"a,omitempty"`
}

func (it Items) Len() int { return len(it.Prompts) + len(it.Collections) + len(it.Archives) }

func (it Items) arg() string {
	b, _ := json.Marshal(it) // numbers only
	return string(b)
}

// itemsCTE names the prompts, collections and archives that go: gonep, gonec and gonea, from
// the Items in ?1. folderCTE has the same for all of a folder.
const itemsCTE = `WITH
	gonep(id) AS (SELECT value FROM json_each(?1, '$.p')),
	gonec(id) AS (SELECT value FROM json_each(?1, '$.c')),
	gonea(id) AS (SELECT value FROM json_each(?1, '$.a'))`

// ItemsContents counts what deleting the items takes with it.
func (s *Store) ItemsContents(it Items) (Contents, error) { return s.contents(itemsCTE, it.arg()) }

func (s *Store) contents(cte string, arg any) (c Contents, err error) {
	err = s.DB.QueryRow(cte+` SELECT
		(SELECT count(*) FROM prompts WHERE id IN gonep),
		(SELECT count(*) FROM drips WHERE prompt_id IN gonep),
		(SELECT count(*) FROM collections WHERE id IN gonec),
		(SELECT count(*) FROM archives WHERE id IN gonea),
		(SELECT count(*) FROM archive_files WHERE archive_id IN gonea),
		(SELECT count(DISTINCT ci.drip_id) FROM collection_drips ci JOIN drips i ON i.id = ci.drip_id
			WHERE i.prompt_id IN gonep AND ci.collection_id NOT IN gonec)`,
		arg).Scan(&c.Prompts, &c.Images, &c.Collections, &c.Archives, &c.ArchiveFiles, &c.Placed)
	return c, err
}

// DeleteItems deletes them with everything in them, image and archive files included: all or
// none. One that is gone already does not matter.
func (s *Store) DeleteItems(it Items) error {
	return s.deleteItems(itemsCTE, it.arg(),
		itemsCTE+` DELETE FROM prompts WHERE id IN gonep`,
		itemsCTE+` DELETE FROM collections WHERE id IN gonec`,
		itemsCTE+` DELETE FROM archives WHERE id IN gonea`)
}

// deleteItems takes what cte names from the search, has rows delete it, and then deletes its files.
func (s *Store) deleteItems(cte string, arg any, rows ...string) error {
	return s.deleteWithImages(cte+` SELECT file FROM drips WHERE prompt_id IN gonep
		UNION ALL SELECT file FROM sources WHERE prompt_id IN gonep AND file <> ''
		UNION ALL SELECT file FROM archive_files WHERE archive_id IN gonea
		UNION ALL SELECT 'prompts/' || id || '/' FROM gonep
		UNION ALL SELECT 'sources/' || id || '/' FROM gonep
		UNION ALL SELECT 'archives/' || id || '/' FROM gonea`, arg, func(tx querier) error {
		for _, q := range append([]string{
			cte + ` DELETE FROM search WHERE kind = 'drip' AND ref_id IN (SELECT id FROM drips WHERE prompt_id IN gonep)`,
			cte + ` DELETE FROM search WHERE kind IN ('revision', 'note') AND ref_id IN
				(SELECT id FROM prompt_revisions WHERE prompt_id IN gonep)`,
			cte + ` DELETE FROM search WHERE kind = 'source' AND ref_id IN (SELECT id FROM sources WHERE prompt_id IN gonep)`,
			cte + ` DELETE FROM search WHERE kind = 'title' AND ref_id IN gonep`,
			cte + ` DELETE FROM search WHERE kind = 'part' AND ref_id IN (SELECT id FROM prompt_parts WHERE prompt_id IN gonep)`,
			cte + ` DELETE FROM search WHERE kind = 'collection' AND ref_id IN gonec`,
			cte + ` DELETE FROM search WHERE kind = 'archive' AND ref_id IN gonea`,
			cte + ` DELETE FROM search WHERE kind = 'archivefile' AND ref_id IN
				(SELECT id FROM archive_files WHERE archive_id IN gonea)`,
		}, rows...) {
			if _, err := tx.Exec(q, arg); err != nil {
				return err
			}
		}
		return nil
	})
}

// MoveItems puts them last into a folder, in the order they stand in now: all or none.
func (s *Store) MoveItems(it Items, folderID int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(itemsCTE+` SELECT 'prompts', id, folder_id, position FROM prompts WHERE id IN gonep
		UNION ALL SELECT 'collections', id, folder_id, position FROM collections WHERE id IN gonec
		UNION ALL SELECT 'archives', id, folder_id, position FROM archives WHERE id IN gonea
		ORDER BY 3, 4, 1 DESC, 2`, it.arg())
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []item
	for rows.Next() {
		var x item
		var folder, position int64
		if err := rows.Scan(&x.table, &x.id, &folder, &position); err != nil {
			return err
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, x := range items {
		if err := moveItem(tx, x, folderID, math.MaxInt); err != nil {
			return err
		}
	}
	return tx.Commit()
}
