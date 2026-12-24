package store

import (
	"database/sql"
	"errors"
	"strings"
)

// Chat is a conversation with the chat model, not about images.
type Chat struct {
	ID        int64
	Title     string
	CreatedAt string
	UpdatedAt string // the last message
	Messages  int    // in listings
	// Personality is who answers in it, an ID (ai.Mate); before there were IDs a name. "" = the default.
	Personality string
	Pinned      bool
}

// ChatMessage is one message of a chat: the user's or the model's answer.
type ChatMessage struct {
	ID        int64
	ChatID    int64
	Role      string // "user" or "assistant"
	Text      string
	CreatedAt string
	Model     string // that wrote an answer, "" = not known, or it was made here
}

// Roles of chat messages.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// chatJob is the condition on jobs of one chat (lane chat, task chat).
const chatJob = `lane = 'chat' AND json_extract(params, '$.task') = 'chat' AND json_extract(params, '$.chat_id') = ?`

// CreateChat starts a chat with a title (only for show).
func (s *Store) CreateChat(title, personality string) (Chat, error) {
	title = strings.TrimSpace(title)
	tx, err := s.DB.Begin()
	if err != nil {
		return Chat{}, err
	}
	defer tx.Rollback()
	t := now()
	res, err := tx.Exec(`INSERT INTO chats (title, created_at, updated_at, personality) VALUES (?, ?, ?, ?)`, title, t, t, personality)
	if err != nil {
		return Chat{}, err
	}
	id, _ := res.LastInsertId()
	if title != "" {
		if err := indexSearch(tx, "chattitle", id, title); err != nil {
			return Chat{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Chat{}, err
	}
	return Chat{ID: id, Title: title, CreatedAt: t, UpdatedAt: t, Personality: personality}, nil
}

// Chats lists all chats, the pinned ones first, and in both parts the one with the newest message first.
func (s *Store) Chats() ([]Chat, error) {
	rows, err := s.DB.Query(`SELECT c.id, c.title, c.created_at, c.updated_at, c.personality, c.pinned,
		(SELECT count(*) FROM chat_messages m WHERE m.chat_id = c.id)
		FROM chats c ORDER BY c.pinned DESC, c.updated_at DESC, c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chat
	for rows.Next() {
		var c Chat
		if err := rows.Scan(&c.ID, &c.Title, &c.CreatedAt, &c.UpdatedAt, &c.Personality, &c.Pinned, &c.Messages); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Chat is one chat, without its messages.
func (s *Store) Chat(id int64) (Chat, error) {
	var c Chat
	err := s.DB.QueryRow(`SELECT id, title, created_at, updated_at, personality, pinned,
		(SELECT count(*) FROM chat_messages m WHERE m.chat_id = chats.id)
		FROM chats WHERE id = ?`, id).Scan(&c.ID, &c.Title, &c.CreatedAt, &c.UpdatedAt, &c.Personality, &c.Pinned, &c.Messages)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// ChatMessages are the messages of a chat in order.
func (s *Store) ChatMessages(chatID int64) ([]ChatMessage, error) {
	rows, err := s.DB.Query(`SELECT id, chat_id, role, text, created_at, model FROM chat_messages
		WHERE chat_id = ? ORDER BY id`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatMessage
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.ChatID, &m.Role, &m.Text, &m.CreatedAt, &m.Model); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddChatMessage adds a message at the end of a chat, as it is.
func (s *Store) AddChatMessage(chatID int64, role, text string) (ChatMessage, error) {
	return s.addChatMessage(chatID, role, text, "")
}

// AddChatAnswer adds what a model answered.
func (s *Store) AddChatAnswer(chatID int64, text, model string) (ChatMessage, error) {
	return s.addChatMessage(chatID, RoleAssistant, text, model)
}

func (s *Store) addChatMessage(chatID int64, role, text, model string) (ChatMessage, error) {
	if role != RoleUser && role != RoleAssistant {
		return ChatMessage{}, errors.New("unknown role " + role)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return ChatMessage{}, err
	}
	defer tx.Rollback()
	t := now()
	res, err := tx.Exec(`UPDATE chats SET updated_at = ? WHERE id = ?`, t, chatID)
	if err != nil {
		return ChatMessage{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ChatMessage{}, ErrNotFound
	}
	if res, err = tx.Exec(`INSERT INTO chat_messages (chat_id, role, text, created_at, model) VALUES (?, ?, ?, ?, ?)`,
		chatID, role, text, t, model); err != nil {
		return ChatMessage{}, err
	}
	id, _ := res.LastInsertId()
	if strings.TrimSpace(text) != "" {
		if err := indexSearch(tx, "chat", id, text); err != nil {
			return ChatMessage{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ChatMessage{}, err
	}
	return ChatMessage{ID: id, ChatID: chatID, Role: role, Text: text, CreatedAt: t, Model: model}, nil
}

// PinChat keeps a chat at the top of the list, or no more. That is no use of it: its time stays.
func (s *Store) PinChat(id int64, on bool) error {
	res, err := s.DB.Exec(`UPDATE chats SET pinned = ? WHERE id = ?`, on, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RenameChat sets the title, which is only for show.
func (s *Store) RenameChat(id int64, title string) error {
	title = strings.TrimSpace(title)
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE chats SET title = ? WHERE id = ?`, title, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := reindexSearch(tx, "chattitle", id, title); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteChat deletes a chat with its messages and its jobs, except one running
// (its answer then has nowhere to go).
func (s *Store) DeleteChat(id int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM search WHERE kind = 'chat' AND ref_id IN (SELECT id FROM chat_messages WHERE chat_id = ?)`,
		`DELETE FROM search WHERE kind = 'chattitle' AND ref_id = ?`,
		`DELETE FROM jobs WHERE state <> 'running' AND ` + chatJob,
		`DELETE FROM chat_messages WHERE chat_id = ?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	res, err := tx.Exec(`DELETE FROM chats WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// LastChatJob is the newest job of a chat: waiting or running for an answer, or how
// the last one ended. ErrNotFound if it has none.
func (s *Store) LastChatJob(chatID int64) (Job, error) {
	return scanJob(s.DB.QueryRow(`SELECT `+jobCols+` FROM jobs WHERE `+chatJob+` ORDER BY id DESC LIMIT 1`, chatID))
}

// ChatPrompt is a prompt shown under a code block of a chat message, mostly made from it.
type ChatPrompt struct {
	PromptSummary
	MessageID int64
	Block     int // from 0
}

// ChatPrompts lists the prompts shown in the messages of a chat, in the order they were made.
func (s *Store) ChatPrompts(chatID int64) ([]ChatPrompt, error) {
	ps, err := s.promptsWhere(`p.id IN (SELECT c.prompt_id FROM chat_prompts c JOIN chat_messages m ON m.id = c.message_id WHERE m.chat_id = ?)`, chatID)
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	byID := map[int64]PromptSummary{}
	for _, p := range ps {
		byID[p.ID] = p
	}
	rows, err := s.DB.Query(`SELECT c.prompt_id, c.message_id, c.block FROM chat_prompts c JOIN chat_messages m ON m.id = c.message_id
		WHERE m.chat_id = ? ORDER BY c.prompt_id`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatPrompt
	for rows.Next() {
		var id int64
		var c ChatPrompt
		if err := rows.Scan(&id, &c.MessageID, &c.Block); err != nil {
			return nil, err
		}
		if p, ok := byID[id]; ok {
			c.PromptSummary = p
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// ShowPrompt shows an existing prompt under a code block (from 0) of a chat message.
func (s *Store) ShowPrompt(messageID int64, block int, promptID int64) error {
	_, err := s.DB.Exec(`INSERT INTO chat_prompts (message_id, block, prompt_id) VALUES (?, ?, ?)`, messageID, block, promptID)
	return err
}
