package store

// StackQueueRow is the stored state of one stack queue entry (object ×
// telescope × filter, identified by GroupKey).
type StackQueueRow struct {
	GroupKey  string
	Object    string
	Telescope string
	Filter    string
	// DoneAt and DoneUntil (RFC 3339, "" = not done) are the user's "done"
	// mark: the entry is hidden until DoneUntil, and nights up to DoneAt
	// never count again.
	DoneAt    string
	DoneUntil string
	// LastProjectID is the last project created from the entry (0 = none).
	LastProjectID int64
}

// ListStackQueue returns every stored stack queue entry state.
func (s *Store) ListStackQueue() ([]StackQueueRow, error) {
	rows, err := s.db.Query(
		`SELECT group_key, object, telescope, filter, done_at, done_until, last_project_id FROM stack_queue`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StackQueueRow{}
	for rows.Next() {
		var r StackQueueRow
		if err := rows.Scan(&r.GroupKey, &r.Object, &r.Telescope, &r.Filter, &r.DoneAt, &r.DoneUntil, &r.LastProjectID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// upsertStackQueue creates the entry's row if needed (with its group
// columns) and then runs set (an UPDATE … SET clause) on it.
func (s *Store) upsertStackQueue(key, object, telescope, filter, set string, args ...any) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(
		`INSERT INTO stack_queue (group_key, object, telescope, filter) VALUES (?, ?, ?, ?)
		 ON CONFLICT(group_key) DO NOTHING`, key, object, telescope, filter); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE stack_queue SET `+set+` WHERE group_key=?`, append(args, key)...); err != nil {
		return err
	}
	return tx.Commit()
}

// SetStackQueueDone marks the entry done at doneAt, hidden until doneUntil
// (both RFC 3339).
func (s *Store) SetStackQueueDone(key, object, telescope, filter, doneAt, doneUntil string) error {
	return s.upsertStackQueue(key, object, telescope, filter, `done_at=?, done_until=?`, doneAt, doneUntil)
}

// ClearStackQueueDone removes the entry's done mark (an unknown key is a no-op).
func (s *Store) ClearStackQueueDone(key string) error {
	_, err := s.db.Exec(`UPDATE stack_queue SET done_at='', done_until='' WHERE group_key=?`, key)
	return err
}

// SetStackQueueProject records the last project created from the entry.
func (s *Store) SetStackQueueProject(key, object, telescope, filter string, projectID int64) error {
	return s.upsertStackQueue(key, object, telescope, filter, `last_project_id=?`, projectID)
}
