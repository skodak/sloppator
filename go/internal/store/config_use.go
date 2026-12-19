package store

// ConfigUse counts what names a config: folders and prompts that set it, and
// images waiting for it.
func (s *Store) ConfigUse(name string) (folders, prompts, queued int, err error) {
	err = s.DB.QueryRow(`SELECT (SELECT count(*) FROM folders WHERE config_name = ?1),
		(SELECT count(*) FROM prompts WHERE config_name = ?1),
		(SELECT count(*) FROM jobs WHERE state = 'queued' AND lane <> 'chat' AND json_extract(params, '$.config_name') = ?1)`, name).
		Scan(&folders, &prompts, &queued)
	return
}

// RenameConfig follows a renamed config: folders, prompts and waiting images
// name it as before. With to = "" the folders and prompts inherit again.
// Images keep the name they were made with.
func (s *Store) RenameConfig(from, to string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"folders", "prompts"} {
		if _, err := tx.Exec(`UPDATE `+table+` SET config_name = ?, updated_at = ? WHERE config_name = ?`, nullString(to), now(), from); err != nil {
			return err
		}
	}
	if to != "" {
		if _, err := tx.Exec(`UPDATE jobs SET params = json_set(params, '$.config_name', ?)
			WHERE state = 'queued' AND lane <> 'chat' AND json_extract(params, '$.config_name') = ?`, to, from); err != nil {
			return err
		}
	}
	return tx.Commit()
}
