package store

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Archive owns pictures: photos of the user's and copies of images, a safety
// copy against deleting a prompt by accident. An item of a folder, beside its
// prompts and collections. Its files are its own: nothing else points at them.
type Archive struct {
	ID       int64
	FolderID int64
	Position int
	Title    string
}

// ArchiveSummary is an archive with what a listing shows.
type ArchiveSummary struct {
	Archive
	Files   int
	Cover   string // uuid of the starred file, else of the first ("" = none)
	Updated string
}

// ArchiveFile is a picture or a video in an archive.
type ArchiveFile struct {
	ID            int64
	ArchiveID     int64
	Position      int
	UUID          string
	File          string // archives/<archive id>/<uuid>.png or .mp4 with its still beside it (Image), relative to the stash
	Name          string // the uploaded file's name, a label only
	Width, Height int
	SourceImageID sql.NullInt64 // copied from that image, while it exists
	CreatedAt     string
	Media         string        // MediaImage or MediaVideo
	Length        time.Duration // of a video
	Lineage       Lineage
	Favorite      bool // the archive's tile
}

// StitchPart is one of the two videos a stitched one was made of: its item, which may be gone since, and which of its
// frames were taken, from 1.
type StitchPart struct {
	ID   int64  `json:"id"`
	UUID string `json:"uuid"`
	From int    `json:"from"`
	To   int    `json:"to"`
	// Where it came from and its own parts, as they were then.
	Origin *Origin      `json:"origin,omitempty"`
	Parts  []StitchPart `json:"parts,omitempty"`
}

// AddCut stores a video made of pieces of another one, as the last item. still is its first picture.
func (s *Store) AddCut(archiveID int64, played, still []byte, length time.Duration, name string, parts []StitchPart) (ArchiveFile, error) {
	return s.addArchiveFile(archiveID, ArchiveFile{Media: MediaVideo, Length: length, Lineage: Lineage{Stitch: parts}}, still, played, name, 0)
}

// AddStitched stores a video made of two others of the archive, as its last item. It begins as the first of them,
// so that has its still.
func (s *Store) AddStitched(first ArchiveFile, played []byte, length time.Duration, name string, parts []StitchPart, transition string, frames int) (ArchiveFile, error) {
	still, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(first.PNG())))
	if err != nil {
		return ArchiveFile{}, err
	}
	return s.addArchiveFile(first.ArchiveID, ArchiveFile{Media: MediaVideo, Length: length, Lineage: Lineage{Stitch: parts, Transition: transition, TransitionFrames: frames}}, still, played, name, 0)
}

func (f ArchiveFile) Video() bool { return f.Media == MediaVideo }
func (f ArchiveFile) Audio() bool { return isAudio(f.Media) }
func (f ArchiveFile) Plays() bool { return plays(f.Media) }

// PNG is the picture, or the still of a video, relative to the stash.
func (f ArchiveFile) PNG() string { return StillFile(f.File) }

// archivePath is where a file of an archive lives: one folder per archive, so that
// an archive can be taken from the stash without Sloppator.
func archivePath(archiveID int64, uuid, ext string) string {
	return "archives/" + strconv.FormatInt(archiveID, 10) + "/" + uuid + ext
}

func (f ArchiveFile) Size() string { return strconv.Itoa(f.Width) + "x" + strconv.Itoa(f.Height) }

const archiveCols = `id, folder_id, position, title`
const archiveFileCols = `id, archive_id, position, uuid, file, name, width, height, source_drip_id, created_at, media, length_ms, lineagejson, favorite`

func scanArchive(r interface{ Scan(...any) error }) (Archive, error) {
	var a Archive
	err := r.Scan(&a.ID, &a.FolderID, &a.Position, &a.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

func scanArchiveFile(r interface{ Scan(...any) error }) (ArchiveFile, error) {
	var f ArchiveFile
	var ms int64
	var lineage string
	err := r.Scan(&f.ID, &f.ArchiveID, &f.Position, &f.UUID, &f.File, &f.Name, &f.Width, &f.Height, &f.SourceImageID, &f.CreatedAt, &f.Media, &ms, &lineage, &f.Favorite)
	f.Lineage = parseLineage(lineage)
	f.Length = time.Duration(ms) * time.Millisecond
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	return f, err
}

func (s *Store) Archive(id int64) (Archive, error) { return archiveByID(s.DB, id) }

func archiveByID(q querier, id int64) (Archive, error) {
	return scanArchive(q.QueryRow(`SELECT `+archiveCols+` FROM archives WHERE id = ?`, id))
}

// Archives lists those of a folder in order, or all (0) by folder.
func (s *Store) Archives(folderID int64) ([]ArchiveSummary, error) {
	rows, err := s.DB.Query(`SELECT `+archiveCols+`, updated_at,
			(SELECT count(*) FROM archive_files f WHERE f.archive_id = a.id),
			ifnull((SELECT uuid FROM archive_files f WHERE f.archive_id = a.id ORDER BY favorite DESC, position, id LIMIT 1), '')
		FROM archives a WHERE ?1 = 0 OR folder_id = ?1 ORDER BY folder_id, position, id`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArchiveSummary
	for rows.Next() {
		var a ArchiveSummary
		if err := rows.Scan(&a.ID, &a.FolderID, &a.Position, &a.Title, &a.Updated, &a.Files, &a.Cover); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateArchive appends an empty one to a folder.
func (s *Store) CreateArchive(folderID int64, title string) (Archive, error) {
	title = strings.TrimSpace(title)
	tx, err := s.DB.Begin()
	if err != nil {
		return Archive{}, err
	}
	defer tx.Rollback()
	if _, err := scanFolder(tx.QueryRow(`SELECT `+folderCols+` FROM folders WHERE id = ?`, folderID)); err != nil {
		return Archive{}, err
	}
	pos, err := nextPosition(tx, folderID)
	if err != nil {
		return Archive{}, err
	}
	t := now()
	res, err := tx.Exec(`INSERT INTO archives (folder_id, position, title, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		folderID, pos, title, t, t)
	if err != nil {
		return Archive{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Archive{}, err
	}
	if err := reindexSearch(tx, "archive", id, title); err != nil {
		return Archive{}, err
	}
	return Archive{ID: id, FolderID: folderID, Position: pos, Title: title}, tx.Commit()
}

// editArchive runs fn on an existing archive, in a transaction, and marks it changed.
func (s *Store) editArchive(id int64, fn func(tx querier) error) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := archiveByID(tx, id); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE archives SET updated_at = ? WHERE id = ?`, now(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// RenameArchive sets the title, which is only for show.
func (s *Store) RenameArchive(id int64, title string) error {
	title = strings.TrimSpace(title)
	return s.editArchive(id, func(tx querier) error {
		if _, err := tx.Exec(`UPDATE archives SET title = ? WHERE id = ?`, title, id); err != nil {
			return err
		}
		return reindexSearch(tx, "archive", id, title)
	})
}

// MoveArchive puts it into folderID at index among the folder's items.
func (s *Store) MoveArchive(id, folderID int64, index int) error {
	return s.editArchive(id, func(tx querier) error {
		return moveItem(tx, item{"archives", id}, folderID, index)
	})
}

// DeleteArchive deletes an archive with its files.
func (s *Store) DeleteArchive(id int64) error {
	if _, err := s.Archive(id); err != nil {
		return err
	}
	return s.deleteWithImages(`SELECT file FROM archive_files WHERE archive_id = ?1 UNION ALL SELECT 'archives/' || ?1 || '/'`, id, func(tx querier) error {
		if _, err := tx.Exec(`DELETE FROM search WHERE kind = 'archive' AND ref_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM search WHERE kind = 'archivefile' AND ref_id IN (SELECT id FROM archive_files WHERE archive_id = ?)`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM archives WHERE id = ?`, id)
		return err
	})
}

// ---- its files

// ArchiveFiles lists an archive's files in order.
func (s *Store) ArchiveFiles(id int64) ([]ArchiveFile, error) {
	return s.archiveFiles(`SELECT `+archiveFileCols+` FROM archive_files WHERE archive_id = ? ORDER BY position, id`, id)
}

func (s *Store) archiveFiles(query string, args ...any) ([]ArchiveFile, error) {
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArchiveFile
	for rows.Next() {
		f, err := scanArchiveFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) ArchiveFile(id int64) (ArchiveFile, error) {
	return scanArchiveFile(s.DB.QueryRow(`SELECT `+archiveFileCols+` FROM archive_files WHERE id = ?`, id))
}

func (s *Store) ArchiveFileByUUID(id string) (ArchiveFile, error) {
	return scanArchiveFile(s.DB.QueryRow(`SELECT `+archiveFileCols+` FROM archive_files WHERE uuid = ?`, id))
}

// AddArchiveFile stores a PNG as the archive's last file, without its metadata,
// under a new uuid: a file of its own, also when it is a copy of image from (0 = an
// upload). name is a label only, which the user may change.
func (s *Store) AddArchiveFile(archiveID int64, pngData []byte, name string, from int64) (ArchiveFile, error) {
	return s.addArchiveFile(archiveID, ArchiveFile{Media: MediaImage}, pngData, nil, name, from)
}

// CopyToArchive stores a copy of an image or video as the archive's last file, under its label.
func (s *Store) CopyToArchive(archiveID int64, img Image) (ArchiveFile, error) {
	name, err := s.ImageLabel(img.ID)
	if err != nil {
		return ArchiveFile{}, err
	}
	pngData, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(img.PNG())))
	if err != nil {
		return ArchiveFile{}, err
	}
	var played []byte
	if img.Plays() {
		if played, err = os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(img.File))); err != nil {
			return ArchiveFile{}, err
		}
	}
	from, err := s.OriginOf(img)
	if err != nil {
		return ArchiveFile{}, err
	}
	return s.addArchiveFile(archiveID, ArchiveFile{Media: img.Media, Length: img.Length, Lineage: Lineage{Origin: from}}, pngData, played, name, img.ID)
}

// CopySourceToArchive stores a copy of a source as the archive's last file.
func (s *Store) CopySourceToArchive(archiveID, sourceID int64) (ArchiveFile, error) {
	x, err := s.Source(sourceID)
	if err != nil {
		return ArchiveFile{}, err
	}
	pngData, err := os.ReadFile(s.path(StillFile(x.File)))
	var played []byte
	from := x.OriginOf()
	if err == nil && x.Plays() { // all of it, whatever frame is chosen
		played, err = os.ReadFile(s.path(x.File))
		from.At = 0
	}
	if err != nil {
		return ArchiveFile{}, err
	}
	return s.addArchiveFile(archiveID, ArchiveFile{Media: x.Media, Length: x.Length, Lineage: Lineage{Origin: from}}, pngData, played, x.Title(), 0)
}

// CopyArchiveFile stores a copy of an item as the archive's last one, with what is known about it.
func (s *Store) CopyArchiveFile(archiveID, fileID int64) (ArchiveFile, error) {
	f, err := s.ArchiveFile(fileID)
	if err != nil {
		return ArchiveFile{}, err
	}
	pngData, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(f.PNG())))
	if err != nil {
		return ArchiveFile{}, err
	}
	var played []byte
	if f.Plays() {
		if played, err = os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(f.File))); err != nil {
			return ArchiveFile{}, err
		}
	}
	return s.addArchiveFile(archiveID, ArchiveFile{Media: f.Media, Length: f.Length, Lineage: f.Lineage}, pngData, played, f.Name, f.SourceImageID.Int64)
}

// addArchiveFile takes the media and length from f. played is nil for a picture.
func (s *Store) addArchiveFile(archiveID int64, f ArchiveFile, pngData, played []byte, name string, from int64) (ArchiveFile, error) {
	pngData, err := CleanPNG(pngData)
	if err != nil {
		return ArchiveFile{}, err
	}
	c, err := png.DecodeConfig(bytes.NewReader(pngData))
	if err != nil {
		return ArchiveFile{}, err
	}
	thumb, err := makeThumb(pngData)
	if err != nil {
		return ArchiveFile{}, err
	}
	u, err := uuid.NewV7()
	if err != nil {
		return ArchiveFile{}, err
	}
	created := time.Now()
	f.ArchiveID, f.UUID, f.Name, f.Width, f.Height = archiveID, u.String(), strings.TrimSpace(name), c.Width, c.Height
	f.CreatedAt = created.UTC().Format(time.RFC3339Nano)
	f.File = archivePath(archiveID, f.UUID, fileExt(f.Media))
	if from != 0 {
		f.SourceImageID = sql.NullInt64{Int64: from, Valid: true}
	}
	abs := filepath.Join(s.Dir, filepath.FromSlash(f.File))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return ArchiveFile{}, err
	}
	if err := writeFiles(abs, pngData, thumb, played); err != nil {
		return ArchiveFile{}, err
	}
	err = s.editArchive(archiveID, func(tx querier) error {
		if err := tx.QueryRow(`SELECT ifnull(max(position), -1) + 1 FROM archive_files WHERE archive_id = ?`, archiveID).Scan(&f.Position); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO archive_files (archive_id, position, uuid, file, name, width, height, source_drip_id, created_at, media, length_ms, lineagejson)
			VALUES (?, ?, ?, ?, ?, ?, ?, (SELECT id FROM drips WHERE id = ?), ?, ?, ?, ?)`,
			archiveID, f.Position, f.UUID, f.File, f.Name, f.Width, f.Height, f.SourceImageID, f.CreatedAt, f.Media, f.Length.Milliseconds(), f.Lineage.json())
		if err != nil {
			return err
		}
		if f.ID, err = res.LastInsertId(); err != nil || f.Name == "" {
			return err
		}
		return indexSearch(tx, "archivefile", f.ID, f.Name)
	})
	if err != nil {
		removeFiles(abs)
		return ArchiveFile{}, err
	}
	return f, nil
}

// maxFileName is the longest name of an archive item, in characters.
const maxFileName = 200

// RenameArchiveFile changes the name of an item; it cannot be empty.
func (s *Store) RenameArchiveFile(id int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("type a name")
	}
	if utf8.RuneCountInString(name) > maxFileName {
		return fmt.Errorf("a name has %d characters at most", maxFileName)
	}
	f, err := s.ArchiveFile(id)
	if err != nil {
		return err
	}
	return s.editArchive(f.ArchiveID, func(tx querier) error {
		if _, err := tx.Exec(`UPDATE archive_files SET name = ? WHERE id = ?`, name, id); err != nil {
			return err
		}
		return reindexSearch(tx, "archivefile", id, name)
	})
}

// SetArchiveFavorite stars an item, making it the archive's tile, or takes the star away.
func (s *Store) SetArchiveFavorite(id int64, on bool) error {
	f, err := s.ArchiveFile(id)
	if err != nil {
		return err
	}
	return s.editArchive(f.ArchiveID, func(tx querier) error {
		_, err := tx.Exec(`UPDATE archive_files SET favorite = (id = ?2 AND ?3) WHERE archive_id = ?1`, f.ArchiveID, id, on)
		return err
	})
}

// ImageLabel names an image for a copy of it: the title of its prompt, else the first
// words of its revision, else the prompt's number; and the revision, as "Hero rev3".
func (s *Store) ImageLabel(id int64) (string, error) { return imageLabel(s.DB, id) }

func imageLabel(q querier, id int64) (string, error) {
	var title, text string
	var promptID int64
	var number, part int
	err := q.QueryRow(`SELECT p.id, p.title, v.text, v.number, `+revisionPart+` FROM drips i JOIN prompts p ON p.id = i.prompt_id
		JOIN prompt_revisions v ON v.id = i.prompt_revision_id WHERE i.id = ?`, id).Scan(&promptID, &title, &text, &number, &part)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	} else if err != nil {
		return "", err
	}
	name := strings.TrimSpace(title)
	if name == "" {
		first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
		name = strings.TrimSpace(first)
		if r := []rune(name); len(r) > labelWords {
			name = strings.TrimSpace(string(r[:labelWords])) + "…"
		}
	}
	if name == "" {
		name = "#" + strconv.FormatInt(promptID, 10)
	}
	return name + " " + RevLabel(part, number), nil
}

// labelWords is how many characters of a revision's first line ImageLabel takes.
const labelWords = 40

// MoveArchiveFile puts a file at index in its archive's order.
func (s *Store) MoveArchiveFile(fileID int64, index int) error {
	f, err := s.ArchiveFile(fileID)
	if err != nil {
		return err
	}
	return s.editArchive(f.ArchiveID, func(tx querier) error {
		ids, err := int64List(tx, `SELECT id FROM archive_files WHERE archive_id = ? AND id <> ? ORDER BY position, id`, f.ArchiveID, fileID)
		if err != nil {
			return err
		}
		return renumber(tx, "archive_files", insertAt(ids, index, fileID))
	})
}

func int64List(q querier, query string, args ...any) ([]int64, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DeleteArchiveFile deletes a file at once, parking it so UndoArchiveFile can
// put it back; ForgetArchiveFile (or PurgeUndo at startup) drops it for good.
func (s *Store) DeleteArchiveFile(id int64) (ArchiveFile, error) {
	f, err := s.ArchiveFile(id)
	if err != nil {
		return f, err
	}
	if err := os.MkdirAll(s.undoDir(), 0o700); err != nil {
		return f, err
	}
	abs, park := filepath.Join(s.Dir, filepath.FromSlash(f.File)), s.parked(f.File)
	if err := moveFiles(abs, park); err != nil {
		return f, err
	}
	err = s.editArchive(f.ArchiveID, func(tx querier) error {
		if _, err := tx.Exec(`DELETE FROM search WHERE kind = 'archivefile' AND ref_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM archive_files WHERE id = ?`, id)
		return err
	})
	if err != nil {
		_ = moveFiles(park, abs)
	}
	return f, err
}

// UndoArchiveFile puts a deleted file back in its place, if its archive is still there.
func (s *Store) UndoArchiveFile(f ArchiveFile) error {
	abs, park := filepath.Join(s.Dir, filepath.FromSlash(f.File)), s.parked(f.File)
	if _, err := os.Stat(park); err != nil {
		return errors.New("the deleted item's file is gone; it cannot be restored")
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return err
	}
	if err := moveFiles(park, abs); err != nil {
		return err
	}
	err := s.editArchive(f.ArchiveID, func(tx querier) error {
		if _, err := tx.Exec(`UPDATE archive_files SET position = position + 1 WHERE archive_id = ? AND position >= ?`, f.ArchiveID, f.Position); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO archive_files (id, archive_id, position, uuid, file, name, width, height, source_drip_id, created_at, media, length_ms, lineagejson, favorite)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, (SELECT id FROM drips WHERE id = ?9), ?10, ?11, ?12, ?13,
				?14 AND NOT EXISTS (SELECT 1 FROM archive_files WHERE archive_id = ?2 AND favorite = 1))`, // another one got the star meanwhile
			f.ID, f.ArchiveID, f.Position, f.UUID, f.File, f.Name, f.Width, f.Height, f.SourceImageID, f.CreatedAt, f.Media, f.Length.Milliseconds(), f.Lineage.json(), f.Favorite)
		if err != nil || f.Name == "" {
			return err
		}
		return indexSearch(tx, "archivefile", f.ID, f.Name)
	})
	if err != nil {
		_ = moveFiles(abs, park)
	}
	return err
}

// ForgetArchiveFile removes a deleted file's parked copy for good.
func (s *Store) ForgetArchiveFile(f ArchiveFile) {
	removeFiles(s.parked(f.File))
	os.Remove(filepath.Dir(filepath.Join(s.Dir, filepath.FromSlash(f.File)))) // only if empty
}

// MarkArchiveViewed notes that a file was looked at now.
func (s *Store) MarkArchiveViewed(id int64) error {
	_, err := s.DB.Exec(`UPDATE archive_files SET viewed_at = ? WHERE id = ?`, now(), id)
	return err
}

// Picture is an image or an archive file, for lists of both.
type Picture struct {
	Archive bool // an archive file, else an image
	ID      int64
	UUID    string
	Size    string
	Media   string
	Length  time.Duration // of what plays
	Name    string        // of an archive item, else what a copy of the image would be called
}

var revSuffix = regexp.MustCompile(` rev\d+$`)

// Stem and Rev are Name in two parts, so that a long one is cut before the number of its revision.
func (p Picture) Stem() string { return strings.TrimSuffix(p.Name, p.Rev()) }

func (p Picture) Rev() string { return revSuffix.FindString(p.Name) }

// LastViewedVoices lists what a voice can be copied from: recordings and videos first, then songs and
// other sounds, of both those looked at last before the others.
func (s *Store) LastViewedVoices(limit int) ([]Picture, error) {
	return s.lastViewed(`media IN ('speech', 'music', 'audio', 'video')`, `media IN ('audio', 'music'), `, limit)
}

// LastViewedSongs lists what a cover can be made of: songs first, then all else that has a sound.
func (s *Store) LastViewedSongs(limit int) ([]Picture, error) {
	return s.lastViewed(`media IN ('speech', 'music', 'audio', 'video')`, `media <> 'music', `, limit)
}

// LastViewedSounds lists recordings, songs and other sounds.
func (s *Store) LastViewedSounds(limit int) ([]Picture, error) {
	return s.lastViewed(`media IN ('speech', 'music', 'audio')`, "", limit)
}

// LastViewedPictures lists the images and archive files looked at last, and then
// the newest others. Videos are left out.
func (s *Store) LastViewedPictures(limit int) ([]Picture, error) {
	return s.lastViewed(`media = 'image'`, "", limit)
}

func (s *Store) lastViewed(which, first string, limit int) ([]Picture, error) {
	rows, err := s.DB.Query(`SELECT arc, id, uuid, size, viewed_at, created_at, media, length_ms, name FROM (
			SELECT 0 AS arc, id, uuid, size, viewed_at, created_at, media, length_ms, '' AS name FROM drips
			UNION ALL SELECT 1, id, uuid, width || 'x' || height, viewed_at, created_at, media, length_ms, name FROM archive_files)
		WHERE `+which+` ORDER BY `+first+`viewed_at DESC NULLS LAST, created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Picture
	for rows.Next() {
		var p Picture
		var viewed, created sql.NullString
		var ms int64
		if err := rows.Scan(&p.Archive, &p.ID, &p.UUID, &p.Size, &viewed, &created, &p.Media, &ms, &p.Name); err != nil {
			return nil, err
		}
		p.Length = time.Duration(ms) * time.Millisecond
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i, p := range out {
		if !p.Archive { // called what a copy of it would be
			if out[i].Name, err = s.ImageLabel(p.ID); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}
