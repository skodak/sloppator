package store

import (
	"cmp"
	"database/sql"
	"errors"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Search finds prompts by title and by the text or note (what Ask AI was asked) of any
// of their revisions, folders, collections, archives and archive items by name, and
// chats by title and messages, in the full-text index (table search).

// Marks around the matched words in a Snippet: control characters, which no indexed
// text has, so that the caller can escape the rest and turn only these into markup.
const (
	MarkOn  = "\x01"
	MarkOff = "\x02"
)

// SearchHit is one result.
type SearchHit struct {
	ID       int64
	FolderID int64  // the folder it is in (a folder: its parent, 0 at the top)
	Path     string // path of that folder ("" at the top)
	Title    string // as shown: a prompt without a title shows its text
	Thumb    string // uuid of its picture ("" = none); of an archive file for an archive
	// Prompts only.
	Edit       bool   // an edit of an image
	Snippet    string // of the best matching revision (or the title), with MarkOn/MarkOff
	InNote     bool   // the snippet is of the revision's note (what Ask AI was asked), not its text
	RevisionID int64  // that revision, 0 when only the title matched
	Number     int    // its number
	InPart     int    // that of its part, 0 = the only one
	PartID     PartID // the part whose name matched
	ImageID    int64  // its newest image, 0 = none
	// Others are the other revisions that match, newest first.
	Others []SearchRevision
	// Chats only: the best matching message, 0 when only the title matched.
	MessageID int64
	// Archive items only: their archive.
	ArchiveID int64
}

// SearchRevision is one more revision of a prompt that matches.
type SearchRevision struct {
	RevisionID int64
	Number     int
	InPart     int
	Snippet    string
	InNote     bool  // of its note
	ImageID    int64 // its newest image, 0 = none
}

// SearchResults are the hits of one search, best first in each group.
type SearchResults struct {
	Prompts, Folders, Collections, Archives, ArchiveFiles, Chats []SearchHit
}

func (r SearchResults) Empty() bool {
	return len(r.Prompts)+len(r.Folders)+len(r.Collections)+len(r.Archives)+len(r.ArchiveFiles)+len(r.Chats) == 0
}

// ftsQuery turns what the user typed into an FTS5 query: every word must appear,
// "…" is a phrase, and the last word is also a prefix while it is being typed (no
// space after it). Every term is quoted, so nothing typed is FTS5 syntax; terms with
// no letter or digit are left out, as the tokenizer would drop them anyway. "" = no
// query.
func ftsQuery(s string) string {
	type term struct {
		text   string
		phrase bool
	}
	var terms []term
	rest := s
	for {
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
		if rest == "" {
			break
		}
		if rest[0] == '"' {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 { // an unclosed quote: a phrase to the end
				terms = append(terms, term{rest[1:], true})
				rest = ""
				break
			}
			terms = append(terms, term{rest[1 : 1+end], true})
			rest = rest[2+end:]
			continue
		}
		end := strings.IndexFunc(rest, func(r rune) bool { return unicode.IsSpace(r) || r == '"' })
		if end < 0 {
			end = len(rest)
		}
		terms = append(terms, term{rest[:end], false})
		rest = rest[end:]
	}
	var out []string
	for i, t := range terms {
		if !strings.ContainsFunc(t.text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			continue
		}
		q := `"` + strings.ReplaceAll(t.text, `"`, `""`) + `"`
		if i == len(terms)-1 && !t.phrase && !strings.ContainsFunc(s[len(s)-1:], unicode.IsSpace) {
			q += "*"
		}
		out = append(out, q)
	}
	return strings.Join(out, " ")
}

// searchRows is how many index rows are read at most; plenty for 100 of each.
const searchRows = 5000

// Search looks for q; at most limit hits in each group.
func (s *Store) Search(q string, limit int) (SearchResults, error) {
	var res SearchResults
	fq := ftsQuery(q)
	if fq == "" {
		return res, nil
	}
	// Images are left out: each has the text of the revision it was made from.
	rows, err := s.DB.Query(`WITH m AS MATERIALIZED (
			SELECT kind, ref_id, bm25(search) AS r, snippet(search, 2, char(1), char(2), '…', 16) AS sn
			FROM search WHERE search MATCH ? AND kind <> 'drip' ORDER BY rank LIMIT ?)
		SELECT 'revision', v.prompt_id, v.id, v.number, `+revisionPart+`, m.r, m.sn, m.kind = 'note' FROM m JOIN prompt_revisions v ON m.kind IN ('revision', 'note') AND v.id = m.ref_id
		UNION ALL
		SELECT 'source', x.prompt_id, 0, 0, 0, m.r, m.sn, 0 FROM m JOIN sources x ON m.kind = 'source' AND x.id = m.ref_id
		UNION ALL
		SELECT 'part', x.prompt_id, x.id, 0, 0, m.r, m.sn, 0 FROM m JOIN prompt_parts x ON m.kind = 'part' AND x.id = m.ref_id
		UNION ALL
		SELECT 'chat', c.chat_id, c.id, 0, 0, m.r, m.sn, 0 FROM m JOIN chat_messages c ON m.kind = 'chat' AND c.id = m.ref_id
		UNION ALL
		SELECT m.kind, m.ref_id, 0, 0, 0, m.r, m.sn, 0 FROM m WHERE m.kind IN ('title', 'folder', 'collection', 'archive', 'archivefile', 'chattitle')
		ORDER BY 6`, fq, searchRows)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	type match struct {
		kind      string
		id, revID int64
		number    int
		inPart    int
		rank      float64
		snippet   string
		note      bool
	}
	var matches []match
	for rows.Next() {
		var m match
		if err := rows.Scan(&m.kind, &m.id, &m.revID, &m.number, &m.inPart, &m.rank, &m.snippet, &m.note); err != nil {
			return res, err
		}
		matches = append(matches, m)
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	rows.Close()

	paths, err := s.folderPaths()
	if err != nil {
		return res, err
	}
	// Prompts: the best match of each, in the order of their best match.
	type promptHit struct {
		hit       SearchHit
		revisions map[int64]bool
		title     string // the title's snippet, if it matched
		source    string // that of the name of a source
		part      string // and of a part
	}
	byPrompt := map[int64]*promptHit{}
	var order []int64
	type place struct {
		kind string
		id   int64
	}
	seen := map[place]bool{}
	chats := map[int64]*SearchHit{}
	var chatOrder []int64
	for _, m := range matches {
		switch m.kind {
		case "chat", "chattitle":
			h := chats[m.id]
			if h == nil {
				h = &SearchHit{ID: m.id}
				chats[m.id] = h
				chatOrder = append(chatOrder, m.id)
			}
			if m.kind == "chat" && h.MessageID == 0 {
				h.MessageID, h.Snippet = m.revID, m.snippet
			} else if m.kind == "chattitle" && h.Snippet == "" {
				h.Snippet = m.snippet
			}
		case "revision", "title", "source", "part":
			h := byPrompt[m.id]
			if h == nil {
				h = &promptHit{hit: SearchHit{ID: m.id}, revisions: map[int64]bool{}}
				byPrompt[m.id] = h
				order = append(order, m.id)
			}
			if m.kind == "title" {
				h.title = m.snippet
			} else if m.kind == "source" {
				h.source = cmp.Or(h.source, m.snippet)
			} else if m.kind == "part" {
				h.part = cmp.Or(h.part, m.snippet)
				h.hit.PartID = cmp.Or(h.hit.PartID, PartID(m.revID))
			} else if !h.revisions[m.revID] {
				h.revisions[m.revID] = true
				if h.hit.RevisionID == 0 {
					h.hit.RevisionID, h.hit.Number, h.hit.InPart, h.hit.Snippet, h.hit.InNote = m.revID, m.number, m.inPart, m.snippet, m.note
				} else {
					h.hit.Others = append(h.hit.Others, SearchRevision{RevisionID: m.revID, Number: m.number, InPart: m.inPart, Snippet: m.snippet, InNote: m.note})
				}
			}
		default:
			if seen[place{m.kind, m.id}] {
				continue
			}
			seen[place{m.kind, m.id}] = true
			if err := s.addPlace(&res, m.kind, m.id, limit, paths); err != nil {
				return res, err
			}
		}
	}
	for _, id := range order {
		if len(res.Prompts) >= limit {
			break
		}
		h := byPrompt[id]
		hit := h.hit
		// Newest first, as in the history.
		sort.Slice(hit.Others, func(i, j int) bool { return hit.Others[i].RevisionID > hit.Others[j].RevisionID })
		for i := range hit.Others {
			o := &hit.Others[i]
			if err := s.DB.QueryRow(`SELECT ifnull((SELECT id FROM drips WHERE prompt_revision_id = ? ORDER BY id DESC LIMIT 1), 0)`,
				o.RevisionID).Scan(&o.ImageID); err != nil {
				return res, err
			}
		}
		var title, latest string
		err := s.DB.QueryRow(`SELECT p.folder_id, p.title, `+promptEdits+`,
				ifnull((SELECT text FROM prompt_revisions WHERE part_id = t.id ORDER BY number DESC LIMIT 1), ''),
				`+promptThumb+`,
				ifnull((SELECT id FROM drips i WHERE i.prompt_revision_id = ? ORDER BY i.id DESC LIMIT 1), 0)
			`+promptFrom+` WHERE `+firstPart+` AND p.id = ?`, hit.RevisionID, id).Scan(&hit.FolderID, &title, &hit.Edit, &latest, &hit.Thumb, &hit.ImageID)
		if errors.Is(err, sql.ErrNoRows) {
			continue // deleted meanwhile
		}
		if err != nil {
			return res, err
		}
		hit.Path = paths[hit.FolderID]
		hit.Title = title
		if hit.Title == "" {
			hit.Title = strings.TrimSpace(latest)
		}
		if hit.Title == "" {
			hit.Title = "(empty prompt)"
		}
		if hit.RevisionID == 0 { // only the title matched, or a part, or a source
			hit.Snippet = cmp.Or(h.title, h.part, h.source)
		}
		res.Prompts = append(res.Prompts, hit)
	}
	for _, id := range chatOrder {
		if len(res.Chats) >= limit {
			break
		}
		h := chats[id]
		if err := s.DB.QueryRow(`SELECT title FROM chats WHERE id = ?`, id).Scan(&h.Title); errors.Is(err, sql.ErrNoRows) {
			continue
		} else if err != nil {
			return res, err
		}
		if h.Title == "" {
			h.Title = "(untitled chat)"
		}
		res.Chats = append(res.Chats, *h)
	}
	return res, nil
}

// addPlace adds a folder, collection, archive or archive item hit to its group.
func (s *Store) addPlace(res *SearchResults, kind string, id int64, limit int, paths map[int64]string) error {
	var group *[]SearchHit
	var q string
	switch kind {
	case "folder":
		group, q = &res.Folders, `SELECT ifnull(parent_id, 0), name, '' FROM folders WHERE id = ?`
	case "collection":
		group, q = &res.Collections, `SELECT c.folder_id, c.title, ifnull((SELECT i.uuid FROM collection_drips ci JOIN drips i ON i.id = ci.drip_id
			WHERE ci.collection_id = c.id ORDER BY ci.cover DESC, ci.position LIMIT 1), '') FROM collections c WHERE c.id = ?`
	case "archive":
		group, q = &res.Archives, `SELECT a.folder_id, a.title, ifnull((SELECT uuid FROM archive_files f
			WHERE f.archive_id = a.id ORDER BY f.favorite DESC, f.position LIMIT 1), '') FROM archives a WHERE a.id = ?`
	case "archivefile":
		if len(res.ArchiveFiles) >= limit {
			return nil
		}
		h := SearchHit{ID: id}
		var arcTitle string
		err := s.DB.QueryRow(`SELECT a.folder_id, a.id, a.title, f.name, f.uuid FROM archive_files f JOIN archives a ON a.id = f.archive_id
			WHERE f.id = ?`, id).Scan(&h.FolderID, &h.ArchiveID, &arcTitle, &h.Title, &h.Thumb)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		if h.Path = paths[h.FolderID]; h.Path != "" {
			h.Path += "/"
		}
		h.Path += arcTitle
		res.ArchiveFiles = append(res.ArchiveFiles, h)
		return nil
	default:
		return nil
	}
	if len(*group) >= limit {
		return nil
	}
	h := SearchHit{ID: id}
	err := s.DB.QueryRow(q, id).Scan(&h.FolderID, &h.Title, &h.Thumb)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	h.Path = paths[h.FolderID]
	*group = append(*group, h)
	return nil
}

// folderPaths maps every folder to its path, and 0 to "".
func (s *Store) folderPaths() (map[int64]string, error) {
	all, err := s.AllFolders()
	if err != nil {
		return nil, err
	}
	byID := map[int64]Folder{}
	for _, f := range all {
		byID[f.ID] = f
	}
	paths := map[int64]string{0: ""}
	var path func(id int64, depth int) string
	path = func(id int64, depth int) string {
		if p, ok := paths[id]; ok {
			return p
		}
		f, ok := byID[id]
		if !ok || depth > 100 {
			return ""
		}
		p := f.Name
		if f.ParentID.Valid {
			if parent := path(f.ParentID.Int64, depth+1); parent != "" {
				p = parent + "/" + f.Name
			}
		}
		paths[id] = p
		return p
	}
	ids := make([]int64, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		path(id, 0)
	}
	return paths, nil
}

var uuidRe = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// FoundUUID is what a uuid in a search names: an image or an archive item.
type FoundUUID struct {
	UUID    string
	Image   *Image       // an image of a prompt
	Archive *ArchiveFile // or an item of an archive
}

// FindUUID looks at the first uuid in s (a uuid, a file name or a path); ok is false
// when s has none. Found is empty when nothing has that uuid.
func (s *Store) FindUUID(q string) (found FoundUUID, ok bool, err error) {
	id := strings.ToLower(uuidRe.FindString(q))
	if id == "" {
		return found, false, nil
	}
	found.UUID = id
	img, err := s.ImageByUUID(id)
	if err == nil {
		found.Image = &img
		return found, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return found, true, err
	}
	f, err := s.ArchiveFileByUUID(id)
	if err == nil {
		found.Archive = &f
		return found, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return found, true, err
	}
	return found, true, nil
}
