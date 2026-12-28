package store

import (
	"time"
)

// SessionStackRow records a stack Eirin made of a project's subs: a night of a
// nightly project, or all lights of a standard project (SessionKey "").
type SessionStackRow struct {
	ID         int64
	ProjectID  int64
	SessionKey string
	// StackPath is the stack in the library; for a standard project, the
	// output in the project folder.
	StackPath  string
	StackCount int // subs that went into it (without any stacks merged in)
	// Subs is how many there were to stack; 0 in rows from before 2.11.
	Subs int
	// Unregistered is how many of them couldn't be aligned (native engine), and
	// Summary says how many were left out and why.
	Unregistered int
	Summary      string
	Livetime     float64
	SubsDeleted  bool
	CreatedAt    string // when the stack was started
}

// AddSessionStack records a finished stack and returns its id.
func (s *Store) AddSessionStack(r SessionStackRow) (int64, error) {
	if r.CreatedAt == "" {
		r.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	res, err := s.db.Exec(
		`INSERT INTO session_stacks (project_id, session_key, stack_path, stack_count, livetime, subs_deleted, created_at, subs, unregistered, summary)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ProjectID, r.SessionKey, r.StackPath, r.StackCount, r.Livetime, boolInt(r.SubsDeleted), r.CreatedAt, r.Subs, r.Unregistered, r.Summary)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// MarkSessionStackSubsDeleted records that the subs of a stack were deleted.
func (s *Store) MarkSessionStackSubsDeleted(id int64) error {
	_, err := s.db.Exec(`UPDATE session_stacks SET subs_deleted=1 WHERE id=?`, id)
	return err
}

// ListSessionStacks returns a project's recorded stacks, oldest first.
func (s *Store) ListSessionStacks(projectID int64) ([]SessionStackRow, error) {
	rows, err := s.db.Query(
		`SELECT id, project_id, session_key, stack_path, stack_count, livetime, subs_deleted, created_at, subs, unregistered, summary
		 FROM session_stacks WHERE project_id=? ORDER BY id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionStackRow{}
	for rows.Next() {
		var r SessionStackRow
		var deleted int
		if err := rows.Scan(&r.ID, &r.ProjectID, &r.SessionKey, &r.StackPath, &r.StackCount, &r.Livetime, &deleted, &r.CreatedAt, &r.Subs, &r.Unregistered, &r.Summary); err != nil {
			return nil, err
		}
		r.SubsDeleted = deleted != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeletedSub is a sub removed from the library after it was stacked.
type DeletedSub struct {
	FileHash  string // 1 MiB prefix hash, as frames.file_hash
	NasPath   string
	StackPath string // the stack it went into
}

// AddDeletedSubs remembers subs deleted after stacking (existing hashes are
// updated), so the importer won't copy them back from the telescope.
func (s *Store) AddDeletedSubs(subs []DeletedSub) error {
	if len(subs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC().Format(time.RFC3339)
	stmt, err := tx.Prepare(
		`INSERT INTO deleted_subs (file_hash, nas_path, stack_path, deleted_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(file_hash) DO UPDATE SET nas_path=excluded.nas_path, stack_path=excluded.stack_path, deleted_at=excluded.deleted_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, d := range subs {
		if d.FileHash == "" {
			continue
		}
		if _, err := stmt.Exec(d.FileHash, d.NasPath, d.StackPath, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetDeletedSubHashes returns the prefix hashes of every sub deleted after stacking.
func (s *Store) GetDeletedSubHashes() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT file_hash FROM deleted_subs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out[h] = true
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
