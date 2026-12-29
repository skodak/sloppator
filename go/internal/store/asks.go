package store

import (
	"database/sql"
	"strings"
)

// What became of an AI answer (asks.outcome).
const (
	AskWaiting   = "waiting"   // not decided yet
	AskAccepted  = "accepted"  // became a revision
	AskDiscarded = "discarded" // also when another answer took its place
	AskRetried   = "retried"   // the same was asked again
	AskOwn       = "own"       // the user generated their own text instead
	AskFailed    = "failed"    // no answer, see Error
)

// What the text is that was asked about.
const (
	AskPrompt = "generate"
	AskEdit   = "edit"
	AskSong   = "song"
)

// AskKind is that of a prompt.
func (p Prompt) AskKind() string {
	switch {
	case p.Edits():
		return AskEdit
	case p.Music():
		return AskSong
	}
	return AskPrompt
}

// Ask is one question to the AI about a prompt, with its answer and what became of it.
type Ask struct {
	ID       int64
	PromptID sql.NullInt64 // gone with the prompt, as are the texts
	Kind     string        // AskPrompt, AskEdit or AskSong
	Task     string        // write | improve | describe
	Request  string        // "" for describe
	BaseText string        // the text it was asked about
	Answer   string
	Error    string
	ImageID  int64 // the image it looked at; 0 = none, or deleted
	Model    string
	Outcome  string
	Asked    string
	Answered string
	// Read only:
	FolderID int64
	Title    string // the prompt's
	Rev      int    // the revision made by Accept; 0 = none, or deleted
	InPart   int    // the number of its part, 0 = the only one
}

// AddAsk records an answered (or failed) question.
func (s *Store) AddAsk(a Ask) (int64, error) {
	// The image may have been deleted while the question waited.
	res, err := s.DB.Exec(`INSERT INTO asks (prompt_id, kind, task, request, base_text, answer, error, drip_id, model, outcome, asked_at, answered_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, (SELECT id FROM drips WHERE id = ?), ?, ?, ?, ?)`,
		a.PromptID, a.Kind, a.Task, a.Request, a.BaseText, a.Answer, a.Error, a.ImageID, a.Model, a.Outcome, a.Asked, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SetAskOutcome says what became of an answer. One deleted from the list meanwhile
// is no error.
func (s *Store) SetAskOutcome(id int64, outcome string) error {
	return setAskOutcome(s.DB, id, outcome, sql.NullInt64{})
}

func setAskOutcome(db querier, id int64, outcome string, revision sql.NullInt64) error {
	_, err := db.Exec(`UPDATE asks SET outcome = ?, revision_id = ? WHERE id = ?`, outcome, revision, id)
	return err
}

// Asked is a question with all the times it was asked.
type Asked struct {
	ID             int64  // of the latest
	Kind           string // AskPrompt, AskEdit or AskSong
	Request        string // "" = describe the image
	Uses, Accepted int
	Last           string
}

// AskedList returns the questions, the latest first, each once however often it was asked.
func (s *Store) AskedList(limit int) ([]Asked, error) {
	rows, err := s.DB.Query(`SELECT max(id), kind, request, count(*), sum(outcome = 'accepted'), max(asked_at)
		FROM asks GROUP BY kind, request ORDER BY max(id) DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Asked
	for rows.Next() {
		var a Asked
		if err := rows.Scan(&a.ID, &a.Kind, &a.Request, &a.Uses, &a.Accepted, &a.Last); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// sameAsk selects the uses of the question of one of them.
const sameAsk = `(kind, request) = (SELECT kind, request FROM asks WHERE id = ?)`

// AskUses returns the times the question of ask id was asked, the latest first.
func (s *Store) AskUses(id int64, limit int) ([]Ask, error) {
	rows, err := s.DB.Query(`SELECT a.id, a.prompt_id, a.kind, a.task, a.request, a.base_text, a.answer, a.error,
		ifnull(a.drip_id, 0), a.model, a.outcome, a.asked_at, a.answered_at, ifnull(p.folder_id, 0), ifnull(p.title, ''), ifnull(v.number, 0), ifnull(`+revisionPart+`, 0)
		FROM asks a LEFT JOIN prompts p ON p.id = a.prompt_id LEFT JOIN prompt_revisions v ON v.id = a.revision_id
		WHERE (a.kind, a.request) = (SELECT kind, request FROM asks WHERE id = ?) ORDER BY a.id DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Ask
	for rows.Next() {
		var a Ask
		if err := rows.Scan(&a.ID, &a.PromptID, &a.Kind, &a.Task, &a.Request, &a.BaseText, &a.Answer, &a.Error,
			&a.ImageID, &a.Model, &a.Outcome, &a.Asked, &a.Answered, &a.FolderID, &a.Title, &a.Rev, &a.InPart); err != nil {
			return nil, err
		}
		a.Title = strings.TrimSpace(a.Title)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, nil
}

// DeleteAsked forgets the question of ask id, all the times it was asked.
func (s *Store) DeleteAsked(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM asks WHERE `+sameAsk, id)
	return err
}

func (s *Store) CountAsks() (n int, err error) {
	err = s.DB.QueryRow(`SELECT count(*) FROM asks`).Scan(&n)
	return n, err
}

// ClearAsks forgets all recorded questions. Answers still waiting stay with their prompts.
func (s *Store) ClearAsks() error {
	_, err := s.DB.Exec(`DELETE FROM asks`)
	return err
}
