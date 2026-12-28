package store

import (
	"database/sql"
	"errors"
	"time"

	sq "github.com/Masterminds/squirrel"
)

// Project kinds.
const (
	// ProjectKindStandard is a Siril project: lights (and session stacks) are
	// stacked together into one picture.
	ProjectKindStandard = "standard"
	// ProjectKindNightly groups lights by night and stacks each night on its
	// own (per-night stacking), so the subs can be deleted afterwards.
	ProjectKindNightly = "nightly"
)

// ValidProjectKind reports whether kind is a known project kind.
func ValidProjectKind(kind string) bool {
	return kind == ProjectKindStandard || kind == ProjectKindNightly
}

// ProjectRow is the raw DB representation of a project.
type ProjectRow struct {
	ID          int64
	Name        string
	Description string
	Folder      string
	CreatedAt   string
	Kind        string
	// StackOptions is the JSON of the last stacking form values ("" = defaults).
	StackOptions string
}

var projectColumns = []string{"id", "name", "description", "folder", "created_at", "kind", "stack_options"}

// ListProjects returns all projects ordered newest first.
func (s *Store) ListProjects() ([]ProjectRow, error) {
	query, args, err := s.qb.
		Select(projectColumns...).
		From("projects").
		OrderBy("created_at DESC").
		ToSql()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var projects []ProjectRow
	for rows.Next() {
		var p ProjectRow
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.Folder, &p.CreatedAt, &p.Kind, &p.StackOptions); err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	if projects == nil {
		projects = []ProjectRow{}
	}
	return projects, rows.Err()
}

// GetProjectByFolder returns the project whose folder is folder; ok is false
// if there is none.
func (s *Store) GetProjectByFolder(folder string) (ProjectRow, bool, error) {
	query, args, err := s.qb.
		Select(projectColumns...).
		From("projects").
		Where(sq.Eq{"folder": folder}).
		ToSql()
	if err != nil {
		return ProjectRow{}, false, err
	}
	var p ProjectRow
	err = s.db.QueryRow(query, args...).Scan(&p.ID, &p.Name, &p.Description, &p.Folder, &p.CreatedAt, &p.Kind, &p.StackOptions)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ProjectRow{}, false, nil
		}
		return ProjectRow{}, false, err
	}
	return p, true, nil
}

// CreateProject inserts a new project record and returns it. An empty kind
// means ProjectKindStandard.
func (s *Store) CreateProject(name, description, folder, kind string) (ProjectRow, error) {
	if kind == "" {
		kind = ProjectKindStandard
	}
	createdAt := time.Now().UTC().Format(time.RFC3339)
	query, args, err := s.qb.
		Insert("projects").
		Columns("name", "description", "folder", "created_at", "kind").
		Values(name, description, folder, createdAt, kind).
		ToSql()
	if err != nil {
		return ProjectRow{}, err
	}
	result, err := s.db.Exec(query, args...)
	if err != nil {
		return ProjectRow{}, err
	}
	id, _ := result.LastInsertId()
	return ProjectRow{
		ID:          id,
		Name:        name,
		Description: description,
		Folder:      folder,
		CreatedAt:   createdAt,
		Kind:        kind,
	}, nil
}

// SetProjectStackOptions stores the project's last stacking form values.
func (s *Store) SetProjectStackOptions(id int64, optionsJSON string) error {
	_, err := s.db.Exec(`UPDATE projects SET stack_options=? WHERE id=?`, optionsJSON, id)
	return err
}

// DeleteProject removes a project by ID, with its per-night stack records
// (does not touch the filesystem).
func (s *Store) DeleteProject(id int64) error {
	query, args, err := s.qb.
		Delete("projects").
		Where(sq.Eq{"id": id}).
		ToSql()
	if err != nil {
		return err
	}
	if _, err = s.db.Exec(query, args...); err != nil {
		return err
	}
	if _, err = s.db.Exec(`DELETE FROM session_stacks WHERE project_id=?`, id); err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM project_kept_frames WHERE project_id=?`, id)
	return err
}
