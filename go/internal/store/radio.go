package store

import (
	"strings"
	"time"
)

// Song is what the radio needs to know of one.
type Song struct {
	ID       int64
	UUID     string
	PromptID int64
	FolderID int64
	Revision int64
	Name     string
	Text     string
	Preset   string
	Seed     int64
	Length   time.Duration
	Seen     bool
	Flagged  bool
}

// Songs lists all songs, or those of a folder with all inside, from old to new.
func (s *Store) Songs(folderID int64) (out []Song, err error) {
	rows, err := s.DB.Query(subtreeCTE+`SELECT i.id, i.uuid, i.prompt_id, p.folder_id, i.prompt_revision_id, p.title, i.prompt, i.preset_name, i.seed, i.length_ms, i.seen,
		EXISTS (SELECT 1 FROM flags f WHERE f.drip_id = i.id)
		FROM drips i JOIN prompts p ON p.id = i.prompt_id WHERE i.media = ?2 AND (?1 = 0 OR p.folder_id IN sub) ORDER BY i.id`, folderID, MediaMusic)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x Song
		var title, text string
		var ms int64
		if err := rows.Scan(&x.ID, &x.UUID, &x.PromptID, &x.FolderID, &x.Revision, &title, &text, &x.Preset, &x.Seed, &ms, &x.Seen, &x.Flagged); err != nil {
			return nil, err
		}
		x.Text, x.Length = text, time.Duration(ms)*time.Millisecond
		if x.Name = strings.TrimSpace(title); x.Name == "" {
			first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
			if x.Name = strings.TrimSpace(first); x.Name == "" {
				x.Name = "#" + itoa(x.PromptID)
			}
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
