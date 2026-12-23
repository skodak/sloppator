package store

// PresetUse counts what names a config: folders and prompts that set it, and
// images waiting for it.
func (s *Store) PresetUse(name string) (folders, prompts, queued int, err error) {
	err = s.DB.QueryRow(`SELECT (SELECT count(DISTINCT folder_id) FROM folder_presets WHERE preset_name = ?1),
		(SELECT count(*) FROM prompts WHERE preset_name = ?1),
		(SELECT count(*) FROM jobs WHERE state = 'queued' AND lane <> 'chat' AND json_extract(params, '$.preset_name') = ?1)`, name).
		Scan(&folders, &prompts, &queued)
	return
}

// RenamePreset follows a renamed config: folders, prompts and waiting images
// name it as before. With to = "" the folders and prompts inherit again.
// Images keep the name they were made with.
func (s *Store) RenamePreset(from, to string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE prompts SET preset_name = ?, updated_at = ? WHERE preset_name = ?`, nullString(to), now(), from); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE folders SET updated_at = ? WHERE id IN (SELECT folder_id FROM folder_presets WHERE preset_name = ?)`, now(), from); err != nil {
		return err
	}
	if to == "" {
		_, err = tx.Exec(`DELETE FROM folder_presets WHERE preset_name = ?`, from)
	} else {
		_, err = tx.Exec(`UPDATE folder_presets SET preset_name = ? WHERE preset_name = ?`, to, from)
	}
	if err != nil {
		return err
	}
	if to != "" {
		if _, err := tx.Exec(`UPDATE jobs SET params = json_set(params, '$.preset_name', ?)
			WHERE state = 'queued' AND lane <> 'chat' AND json_extract(params, '$.preset_name') = ?`, to, from); err != nil {
			return err
		}
	}
	return tx.Commit()
}
