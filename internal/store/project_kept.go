package store

// KeepProjectFrames records that the user chose to keep these frames of the
// project although its frame check flagged them.
func (s *Store) KeepProjectFrames(projectID int64, nasPaths []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, p := range nasPaths {
		if _, err := tx.Exec(
			`INSERT INTO project_kept_frames (project_id, nas_path) VALUES (?, ?)
			 ON CONFLICT(project_id, nas_path) DO NOTHING`, projectID, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UnkeepProjectFrames forgets KeepProjectFrames for these frames.
func (s *Store) UnkeepProjectFrames(projectID int64, nasPaths []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, p := range nasPaths {
		if _, err := tx.Exec(`DELETE FROM project_kept_frames WHERE project_id=? AND nas_path=?`, projectID, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ProjectKeptFrames returns the frames the user kept in the project.
func (s *Store) ProjectKeptFrames(projectID int64) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT nas_path FROM project_kept_frames WHERE project_id=?`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out[p] = true
	}
	return out, rows.Err()
}
