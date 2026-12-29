package store

import (
	"database/sql"
	"errors"
	"strings"
)

// Collection is an ordered list of images from any prompts: a story. It is an
// item of a folder, beside its prompts.
type Collection struct {
	ID       int64
	FolderID int64
	Position int
	Title    string
}

// CollectionSummary is a collection with what a listing shows.
type CollectionSummary struct {
	Collection
	Images  int
	Cover   string // uuid of the front page, else of the first image ("" = none)
	Updated string // last change, also of its images
}

// CollectionImage is an image at its place in a collection.
type CollectionImage struct {
	Image
	Cover       bool
	Rev         int // number of its revision
	InPart      int // and of its part, 0 = the only one
	FolderID    int64
	PromptTitle string
}

// Place is where an image is in a collection, to put it back.
type Place struct {
	CollectionID int64
	Position     int
	Cover        bool
}

const collectionCols = `id, folder_id, position, title`

func scanCollection(r interface{ Scan(...any) error }) (Collection, error) {
	var c Collection
	err := r.Scan(&c.ID, &c.FolderID, &c.Position, &c.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// ---- the items of a folder: prompts, collections and archives share one order

type item struct {
	table string // prompts, collections or archives
	id    int64
}

// nextPosition is the place after a folder's last item.
func nextPosition(q querier, folderID int64) (pos int, err error) {
	err = q.QueryRow(`SELECT max(
		(SELECT ifnull(max(position), -1) FROM prompts WHERE folder_id = ?1),
		(SELECT ifnull(max(position), -1) FROM collections WHERE folder_id = ?1),
		(SELECT ifnull(max(position), -1) FROM archives WHERE folder_id = ?1)) + 1`, folderID).Scan(&pos)
	return
}

// folderItems lists a folder's items in order, without one.
func folderItems(q querier, folderID int64, without item) ([]item, error) {
	rows, err := q.Query(`SELECT 'prompts', id, position FROM prompts WHERE folder_id = ?1
		UNION ALL SELECT 'collections', id, position FROM collections WHERE folder_id = ?1
		UNION ALL SELECT 'archives', id, position FROM archives WHERE folder_id = ?1
		ORDER BY 3, 1 DESC, 2`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []item
	for rows.Next() {
		var it item
		var pos int
		if err := rows.Scan(&it.table, &it.id, &pos); err != nil {
			return nil, err
		}
		if it != without {
			out = append(out, it)
		}
	}
	return out, rows.Err()
}

func renumberItems(tx querier, items []item) error {
	for i, it := range items {
		if _, err := tx.Exec(`UPDATE `+it.table+` SET position = ? WHERE id = ?`, i, it.id); err != nil {
			return err
		}
	}
	return nil
}

// moveItem puts an existing item into folderID at index.
func moveItem(tx querier, it item, folderID int64, index int) error {
	if _, err := scanFolder(tx.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, folderID)); err != nil {
		return err
	}
	items, err := folderItems(tx, folderID, it)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE `+it.table+` SET folder_id = ?, updated_at = ? WHERE id = ?`, folderID, now(), it.id); err != nil {
		return err
	}
	return renumberItems(tx, insertAt(items, index, it))
}

// ---- collections

func (s *Store) Collection(id int64) (Collection, error) { return collection(s.DB, id) }

func collection(q querier, id int64) (Collection, error) {
	return scanCollection(q.QueryRow(`SELECT `+collectionCols+` FROM collections WHERE id = ?`, id))
}

// Collections lists those of a folder in order, or all (0) by folder.
func (s *Store) Collections(folderID int64) ([]CollectionSummary, error) {
	rows, err := s.DB.Query(`SELECT `+collectionCols+`,
			updated_at, (SELECT count(*) FROM collection_drips ci WHERE ci.collection_id = c.id),
			ifnull((SELECT i.uuid FROM collection_drips ci JOIN drips i ON i.id = ci.drip_id
				WHERE ci.collection_id = c.id ORDER BY ci.cover DESC, ci.position, ci.drip_id LIMIT 1), '')
		FROM collections c WHERE ?1 = 0 OR folder_id = ?1 ORDER BY folder_id, position, id`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CollectionSummary
	for rows.Next() {
		var c CollectionSummary
		if err := rows.Scan(&c.ID, &c.FolderID, &c.Position, &c.Title, &c.Updated, &c.Images, &c.Cover); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CreateCollection appends an empty one to a folder.
func (s *Store) CreateCollection(folderID int64, title string) (Collection, error) {
	title = strings.TrimSpace(title)
	tx, err := s.DB.Begin()
	if err != nil {
		return Collection{}, err
	}
	defer tx.Rollback()
	if _, err := scanFolder(tx.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, folderID)); err != nil {
		return Collection{}, err
	}
	pos, err := nextPosition(tx, folderID)
	if err != nil {
		return Collection{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO collections (folder_id, position, title, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		folderID, pos, title, t, t)
	if err != nil {
		return Collection{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Collection{}, err
	}
	if err := reindexSearch(tx, "collection", id, title); err != nil {
		return Collection{}, err
	}
	return Collection{ID: id, FolderID: folderID, Position: pos, Title: title}, tx.Commit()
}

// editCollection runs fn on an existing collection, in a transaction, and marks
// it changed.
func (s *Store) editCollection(id int64, fn func(tx querier) error) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := collection(tx, id); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE collections SET updated_at = ? WHERE id = ?`, now(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// RenameCollection sets the title, which is only for show.
func (s *Store) RenameCollection(id int64, title string) error {
	title = strings.TrimSpace(title)
	return s.editCollection(id, func(tx querier) error {
		if _, err := tx.Exec(`UPDATE collections SET title = ? WHERE id = ?`, title, id); err != nil {
			return err
		}
		return reindexSearch(tx, "collection", id, title)
	})
}

// MoveCollection puts it into folderID at index among the folder's items.
func (s *Store) MoveCollection(id, folderID int64, index int) error {
	return s.editCollection(id, func(tx querier) error {
		return moveItem(tx, item{"collections", id}, folderID, index)
	})
}

// DeleteCollection deletes the list; the images stay with their prompts.
func (s *Store) DeleteCollection(id int64) error {
	return s.editCollection(id, func(tx querier) error {
		if _, err := tx.Exec(`DELETE FROM search WHERE kind = 'collection' AND ref_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM collections WHERE id = ?`, id)
		return err
	})
}

// ---- its images

// CollectionImages lists the images in reading order.
func (s *Store) CollectionImages(id int64) ([]CollectionImage, error) {
	images, err := s.images(`SELECT `+imageCols+` FROM drips JOIN (SELECT drip_id, position AS place
		FROM collection_drips WHERE collection_id = ?) ON drip_id = id ORDER BY place, id`, id)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT ci.drip_id, ci.cover, v.number, `+revisionPart+`, p.folder_id, p.title
		FROM collection_drips ci JOIN drips i ON i.id = ci.drip_id
		JOIN prompts p ON p.id = i.prompt_id JOIN prompt_revisions v ON v.id = i.prompt_revision_id
		WHERE ci.collection_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	more := map[int64]CollectionImage{}
	for rows.Next() {
		var img int64
		var c CollectionImage
		if err := rows.Scan(&img, &c.Cover, &c.Rev, &c.InPart, &c.FolderID, &c.PromptTitle); err != nil {
			return nil, err
		}
		more[img] = c
	}
	var out []CollectionImage
	for _, img := range images {
		c := more[img.ID]
		c.Image = img
		out = append(out, c)
	}
	return out, rows.Err()
}

// AddToCollection appends images in the order given. Those it has already keep
// their place; those deleted meanwhile are left out, and so are videos.
func (s *Store) AddToCollection(id int64, images []int64) (added int, err error) {
	err = s.editCollection(id, func(tx querier) error {
		for _, img := range images {
			res, err := tx.Exec(`INSERT OR IGNORE INTO collection_drips (collection_id, drip_id, position)
				SELECT ?1, id, (SELECT ifnull(max(position), -1) + 1 FROM collection_drips WHERE collection_id = ?1)
				FROM drips WHERE id = ?2 AND media = 'image'`, id, img)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			added += int(n)
		}
		return nil
	})
	return
}

// RemoveFromCollection takes an image out and returns its place, for PutBack.
func (s *Store) RemoveFromCollection(id, image int64) (at Place, err error) {
	err = s.editCollection(id, func(tx querier) error {
		places, err := placesOf(tx, image)
		if err != nil {
			return err
		}
		for _, p := range places {
			if p.CollectionID == id {
				at = p
				_, err := tx.Exec(`DELETE FROM collection_drips WHERE collection_id = ? AND drip_id = ?`, id, image)
				return err
			}
		}
		return ErrNotFound
	})
	return
}

// PutBack undoes RemoveFromCollection.
func (s *Store) PutBack(image int64, at Place) error {
	return s.editCollection(at.CollectionID, func(tx querier) error {
		if _, err := scanImage(tx.QueryRow(`SELECT `+imageCols+` FROM drips WHERE id = ?`, image)); err != nil {
			return err
		}
		return putBack(tx, image, []Place{at})
	})
}

func placesOf(q querier, image int64) ([]Place, error) {
	rows, err := q.Query(`SELECT collection_id, position, cover FROM collection_drips WHERE drip_id = ?`, image)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Place
	for rows.Next() {
		var p Place
		if err := rows.Scan(&p.CollectionID, &p.Position, &p.Cover); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// putBack puts an image into the collections that are still there. A front page
// picked since stays.
func putBack(tx querier, image int64, places []Place) error {
	for _, p := range places {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO collection_drips (collection_id, drip_id, position, cover)
			SELECT id, ?2, ?3, ?4 AND NOT EXISTS (SELECT 1 FROM collection_drips WHERE collection_id = ?1 AND cover = 1)
			FROM collections WHERE id = ?1`, p.CollectionID, image, p.Position, p.Cover); err != nil {
			return err
		}
	}
	return nil
}

// MoveInCollection puts an image at index among the others.
func (s *Store) MoveInCollection(id, image int64, index int) error {
	return s.editCollection(id, func(tx querier) error { return placeAt(tx, id, image, index, false) })
}

// PutInCollection is MoveInCollection that also takes an image that is not in
// the collection yet.
func (s *Store) PutInCollection(id, image int64, index int) error {
	return s.editCollection(id, func(tx querier) error {
		if _, err := scanImage(tx.QueryRow(`SELECT `+imageCols+` FROM drips WHERE id = ?`, image)); err != nil {
			return err
		}
		return placeAt(tx, id, image, index, true)
	})
}

func placeAt(tx querier, id, image int64, index int, add bool) error {
	ids, err := idList(tx, `SELECT drip_id FROM collection_drips WHERE collection_id = ? ORDER BY position, drip_id`, id)
	if err != nil {
		return err
	}
	others := make([]int64, 0, len(ids))
	for _, x := range ids {
		if x != image {
			others = append(others, x)
		}
	}
	if len(others) == len(ids) {
		if !add {
			return ErrNotFound
		}
		if img, err := scanImage(tx.QueryRow(`SELECT `+imageCols+` FROM drips WHERE id = ?`, image)); err != nil {
			return err
		} else if img.Plays() {
			return errors.New("collections are for images only")
		}
		if _, err := tx.Exec(`INSERT INTO collection_drips (collection_id, drip_id, position) VALUES (?, ?, ?)`, id, image, len(ids)); err != nil {
			return err
		}
	}
	for i, x := range insertAt(others, index, image) {
		if _, err := tx.Exec(`UPDATE collection_drips SET position = ? WHERE collection_id = ? AND drip_id = ?`, i, id, x); err != nil {
			return err
		}
	}
	return nil
}

// SetCover picks the front page, or goes back to the first image.
func (s *Store) SetCover(id, image int64, on bool) error {
	return s.editCollection(id, func(tx querier) error {
		var there bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM collection_drips WHERE collection_id = ? AND drip_id = ?)`,
			id, image).Scan(&there); err != nil {
			return err
		}
		if !there {
			return ErrNotFound
		}
		_, err := tx.Exec(`UPDATE collection_drips SET cover = (drip_id = ?2 AND ?3) WHERE collection_id = ?1`, id, image, on)
		return err
	})
}

// What InCollections counts by.
const (
	ByImage    = "id"
	ByRevision = "prompt_revision_id"
	ByPrompt   = "prompt_id"
	ByPart     = "(SELECT v.part_id FROM prompt_revisions v WHERE v.id = drips.prompt_revision_id)"
)

// InCollections counts the images of a prompt, part or revision (or the one image)
// that are in any collection.
func (s *Store) InCollections(by string, id int64) (n int, err error) {
	err = s.DB.QueryRow(`SELECT count(*) FROM drips WHERE `+by+` = ? AND id IN (SELECT drip_id FROM collection_drips)`, id).Scan(&n)
	return
}
