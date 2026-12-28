package store

import (
	"database/sql"
	"errors"
	"strconv"

	sq "github.com/Masterminds/squirrel"
)

// Preference keys — shared with the frontend via the Prefs struct so both
// sides stay in sync.
const (
	KeyRootFolder          = "root_folder"
	KeyBasicCollapsed      = "basic_collapsed"
	KeyAdvancedCollapsed   = "advanced_collapsed"
	KeyStretchEnabled      = "stretch_enabled"
	KeyStretchLevel        = "stretch_level"
	KeyColumnConfig        = "column_config"
	KeyLibraryColumnConfig = "library_column_config"
	KeySirilPath           = "siril_path"
	KeyGraXpertPath        = "graxpert_path"
	// KeyNativeStackerPath is the eirin-stack executable ("" = next to Eirin,
	// else PATH).
	KeyNativeStackerPath = "native_stacker_path"
	KeyProjectsFolder    = "projects_folder"
	KeyTheme             = "theme"
	KeyUIState           = "ui_state"
	// KeySnapshotEnabled turns on publishing a library snapshot to
	// <root>/.eirin/library.db for the read-only server viewer.
	KeySnapshotEnabled = "snapshot_enabled"
	// KeyStackQueue holds the stack queue's settings (JSON of
	// stackqueue.Settings); read and written by the queue, not part of Prefs.
	KeyStackQueue = "stack_queue"
	// KeyAutoAnalyze is "false" when background analysis of the library is
	// off (on by default); read by internal/app/autoanalyze.go.
	KeyAutoAnalyze = "auto_analyze"
	// KeyPointingBackfilled is set once the header pointing of frames indexed
	// before it was kept has been filled in.
	KeyPointingBackfilled = "pointing_backfilled"
	// KeyDecSignsChecked is set once declinations that lost their minus sign
	// were repaired, to the root it was done for.
	KeyDecSignsChecked = "dec_signs_checked"
)

// Prefs is the typed snapshot of all user preferences, serialised to/from the
// database as plain strings.
type Prefs struct {
	RootFolder          string `json:"rootFolder"`
	BasicCollapsed      bool   `json:"basicCollapsed"`
	AdvancedCollapsed   bool   `json:"advancedCollapsed"`
	StretchEnabled      bool   `json:"stretchEnabled"`
	StretchLevel        int    `json:"stretchLevel"`
	ColumnConfig        string `json:"columnConfig"`
	LibraryColumnConfig string `json:"libraryColumnConfig"`
	SirilPath           string `json:"sirilPath"`
	GraXpertPath        string `json:"graxpertPath"`
	NativeStackerPath   string `json:"nativeStackerPath"`
	ProjectsFolder      string `json:"projectsFolder"`
	Theme               string `json:"theme"`
	// UIState is an opaque JSON blob owned by the frontend (layout, last
	// view, …). Empty by default.
	UIState string `json:"uiState"`
	// SnapshotEnabled: publish a library snapshot for the server viewer.
	SnapshotEnabled bool `json:"snapshotEnabled"`
}

// DefaultPrefs returns the out-of-the-box preference values.
func DefaultPrefs() Prefs {
	return Prefs{
		BasicCollapsed:      false,
		AdvancedCollapsed:   true,
		StretchEnabled:      true,
		StretchLevel:        2,
		ColumnConfig:        "",
		LibraryColumnConfig: "",
	}
}

// Load reads all preferences from the database, filling in defaults for any
// missing keys.
func (s *Store) Load() Prefs {
	p := DefaultPrefs()
	if v, ok := s.getString(KeyRootFolder); ok {
		p.RootFolder = v
	}
	if v, ok := s.getString(KeyBasicCollapsed); ok {
		p.BasicCollapsed = v == "true"
	}
	if v, ok := s.getString(KeyAdvancedCollapsed); ok {
		p.AdvancedCollapsed = v == "true"
	}
	if v, ok := s.getString(KeyStretchEnabled); ok {
		p.StretchEnabled = v == "true"
	}
	if v, ok := s.getString(KeyStretchLevel); ok {
		if n, err := strconv.Atoi(v); err == nil {
			p.StretchLevel = n
		}
	}
	if v, ok := s.getString(KeyColumnConfig); ok {
		p.ColumnConfig = v
	}
	if v, ok := s.getString(KeyLibraryColumnConfig); ok {
		p.LibraryColumnConfig = v
	}
	if v, ok := s.getString(KeySirilPath); ok {
		p.SirilPath = v
	}
	if v, ok := s.getString(KeyGraXpertPath); ok {
		p.GraXpertPath = v
	}
	if v, ok := s.getString(KeyNativeStackerPath); ok {
		p.NativeStackerPath = v
	}
	if v, ok := s.getString(KeyProjectsFolder); ok {
		p.ProjectsFolder = v
	}
	if v, ok := s.getString(KeyTheme); ok {
		p.Theme = v
	}
	if v, ok := s.getString(KeyUIState); ok {
		p.UIState = v
	}
	if v, ok := s.getString(KeySnapshotEnabled); ok {
		p.SnapshotEnabled = v == "true"
	}
	return p
}

// Set persists a single preference by key. Value is always stored as a string.
func (s *Store) Set(key, value string) error {
	query, args, err := s.qb.
		Insert("preferences").
		Columns("key", "value").
		Values(key, value).
		Suffix("ON CONFLICT(key) DO UPDATE SET value = excluded.value").
		ToSql()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(query, args...)
	return err
}

// Get returns the raw value stored under key, and whether it exists. For keys
// outside the typed Prefs struct (e.g. snapshot metadata).
func (s *Store) Get(key string) (string, bool) {
	return s.getString(key)
}

func (s *Store) getString(key string) (string, bool) {
	query, args, err := s.qb.
		Select("value").
		From("preferences").
		Where(sq.Eq{"key": key}).
		ToSql()
	if err != nil {
		return "", false
	}
	var val string
	if err := s.db.QueryRow(query, args...).Scan(&val); errors.Is(err, sql.ErrNoRows) || err != nil {
		return "", false
	}
	return val, true
}
