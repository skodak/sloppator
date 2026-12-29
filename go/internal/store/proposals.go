package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// ProposalMeta is what a pending AI proposal answers: stored as JSON in
// prompt_parts.proposal_request.
type ProposalMeta struct {
	Task     string `json:"task"`             // write | improve | describe
	Request  string `json:"request"`          // what the user asked for ("" for describe)
	BaseText string `json:"base"`             // the editor text it was asked about
	Source   string `json:"source"`           // what was described ("image #12", "upload x.jpg")
	ImageID  int64  `json:"drip_id"`          // describe: the image, for Try again
	AskID    int64  `json:"ask_id,omitempty"` // its row in asks
}

// Proposal is a part's pending AI answer.
type Proposal struct {
	Text string
	Meta ProposalMeta
}

// SetProposal stores an AI answer for the part, replacing any pending one.
func (s *Store) SetProposal(part PartID, text string, meta ProposalMeta) error {
	b, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	var base sql.NullInt64
	if v, err := latestRevision(s.DB, part); err == nil {
		base = sql.NullInt64{Int64: v.ID, Valid: true}
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	res, err := s.DB.Exec(`UPDATE prompt_parts SET proposal_text = ?, proposal_request = ?, proposal_base = ?, updated_at = ?
		WHERE id = ?`, text, string(b), base, now(), part)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetProposal returns the part's pending proposal (ErrNotFound if none).
func (s *Store) GetProposal(part PartID) (Proposal, error) { return getProposal(s.DB, part) }

func getProposal(db querier, part PartID) (Proposal, error) {
	var text, meta sql.NullString
	err := db.QueryRow(`SELECT proposal_text, proposal_request FROM prompt_parts WHERE id = ?`, part).Scan(&text, &meta)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !text.Valid {
		return Proposal{}, ErrNotFound
	} else if err != nil {
		return Proposal{}, err
	}
	p := Proposal{Text: text.String}
	if meta.Valid {
		_ = json.Unmarshal([]byte(meta.String), &p.Meta)
	}
	return p, nil
}

// ClearProposal drops the part's pending proposal.
func (s *Store) ClearProposal(part PartID) error {
	return clearProposal(s.DB, part)
}

// AcceptProposal makes the proposal's text the part's new revision and drops
// the proposal and the draft. The editor's text, if not saved yet, becomes a
// revision of its own first, so that accepting never loses an edit.
func (s *Store) AcceptProposal(part PartID, editor, text, source, note string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, err := latestRevision(tx, part)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if strings.TrimSpace(editor) != "" && editor != cur.Text { // changed marks go into the next one
		if _, _, err := saveText(tx, part, editor, "edit", ""); err != nil {
			return err
		}
	}
	v, _, err := saveText(tx, part, text, source, note)
	if err != nil {
		return err
	}
	p, err := getProposal(tx, part)
	if err == nil {
		err = setAskOutcome(tx, p.Meta.AskID, AskAccepted, sql.NullInt64{Int64: v.ID, Valid: true})
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if err := clearProposal(tx, part); err != nil {
		return err
	}
	return tx.Commit()
}

func clearProposal(db querier, part PartID) error {
	_, err := db.Exec(`UPDATE prompt_parts SET proposal_text = NULL, proposal_request = NULL, proposal_base = NULL, updated_at = ?
		WHERE id = ? AND proposal_text IS NOT NULL`, now(), part)
	return err
}
