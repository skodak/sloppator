package store

import (
	"crypto/sha256"
	"time"
)

// Login sessions. The browser holds a random token; only its sha256 is
// stored, so a copy of the database does not log anyone in.

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// CreateSession records token as logged in until now+ttl.
func (s *Store) CreateSession(token string, ttl time.Duration) error {
	t := time.Now().UTC()
	_, err := s.DB.Exec(`INSERT INTO sessions (token_hash, created_at, expires_at) VALUES (?, ?, ?)`,
		tokenHash(token), t.Format(time.RFC3339Nano), t.Add(ttl).Format(time.RFC3339Nano))
	return err
}

// SessionValid reports whether token is a live session.
func (s *Store) SessionValid(token string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`SELECT count(*) FROM sessions WHERE token_hash = ? AND expires_at > ?`,
		tokenHash(token), now()).Scan(&n)
	return n > 0, err
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.DB.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash(token))
	return err
}

// DeleteSessions logs everyone out (a new password) and drops expired rows.
func (s *Store) DeleteSessions(all bool) error {
	if all {
		_, err := s.DB.Exec(`DELETE FROM sessions`)
		return err
	}
	_, err := s.DB.Exec(`DELETE FROM sessions WHERE expires_at <= ?`, now())
	return err
}

// Stamp is a cheap fingerprint of the database content the web UI shows. The
// web UI's watcher compares it once a second, so changes made by another
// process reach open pages too. Drafts are left out on purpose:
// typing must not refresh anything.
type Stamp struct {
	// Images: count, max id, which ones are starred (the sum of their ids:
	// moving a star changes it) — what the strip, stage and tiles show.
	Images, ImagesMax, Favorites int64
	// Sources: count and max id; their other changes are edits of the prompt.
	Sources, SourcesMax int64
	// Unseen: new-image counts only (folder badges, the tab title).
	Unseen int64
	// Prompts: revisions, prompts and folders, with their last edits.
	Revisions, Prompts, Folders  int64
	Parts                        int64
	PromptsEdited, FoldersEdited string
	// Collections: their number, and the last change of one or of its images.
	Collections       int64
	CollectionsEdited string
	// Archives: the same.
	Archives       int64
	ArchivesEdited string
}

func (s *Store) Stamp() (Stamp, error) {
	var st Stamp
	err := s.DB.QueryRow(`SELECT
		(SELECT count(*) FROM drips), (SELECT ifnull(max(id), 0) FROM drips),
		(SELECT ifnull(sum(id * favorite), 0) FROM drips), (SELECT count(*) FROM drips WHERE seen = 0),
		(SELECT count(*) FROM sources), (SELECT ifnull(max(id), 0) FROM sources),
		(SELECT ifnull(max(id), 0) FROM prompt_revisions),
		(SELECT count(*) FROM prompts), (SELECT count(*) FROM folders), (SELECT count(*) FROM prompt_parts),
		(SELECT ifnull(max(updated_at), '') FROM prompts), (SELECT ifnull(max(updated_at), '') FROM folders),
		(SELECT count(*) FROM collections), (SELECT ifnull(max(updated_at), '') FROM collections),
		(SELECT count(*) FROM archives), (SELECT ifnull(max(updated_at), '') FROM archives)`).
		Scan(&st.Images, &st.ImagesMax, &st.Favorites, &st.Unseen, &st.Sources, &st.SourcesMax, &st.Revisions, &st.Prompts, &st.Folders, &st.Parts,
			&st.PromptsEdited, &st.FoldersEdited, &st.Collections, &st.CollectionsEdited, &st.Archives, &st.ArchivesEdited)
	return st, err
}
