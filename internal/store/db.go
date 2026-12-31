package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	sq "github.com/Masterminds/squirrel"
	_ "modernc.org/sqlite"
)

// EnvDBPath is the environment variable that overrides the default database path.
// Set it to a custom file path to redirect the database away from the platform
// config directory — used in tests and for user-configurable storage locations.
const EnvDBPath = "EIRIN_DB_PATH"

// Store is the SQLite-backed preference and frame repository.
type Store struct {
	db   *sql.DB
	qb   sq.StatementBuilderType
	path string // filesystem path of the database file

	backupMu sync.Mutex // one Backup at a time: they share a temporary file
}

// DBPath returns the filesystem path of the SQLite database file.
func (s *Store) DBPath() string { return s.path }

// NewStore opens (or creates) the SQLite database. If the EIRIN_DB_PATH
// environment variable is set, it is used as the path; otherwise the platform
// config directory ($XDG_CONFIG_HOME/eirin/prefs.db on Linux, etc.) is used.
func NewStore() (*Store, error) {
	return NewStoreAt(DefaultPath())
}

// DefaultPath is where NewStore keeps the database.
func DefaultPath() string {
	if path := os.Getenv(EnvDBPath); path != "" {
		return path
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "eirin", "prefs.db")
}

// NewStoreAt opens (or creates) a SQLite database at an explicit path.
// The parent directory is created automatically when it does not exist.
func NewStoreAt(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: single writer

	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to open: %w", err)
	}

	qb := sq.StatementBuilder.PlaceholderFormat(sq.Question)
	return &Store{db: db, qb: qb, path: path}, nil
}

// Close releases the database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// migrate runs all pending migrations against db.
// Migrations are numbered sequentially; each is applied exactly once and the
// version is recorded in the schema_migrations table.
func migrate(db *sql.DB) error {
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		return err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version   INTEGER PRIMARY KEY NOT NULL,
			applied_at TEXT NOT NULL DEFAULT (datetime('now'))
		)
	`); err != nil {
		return err
	}

	for _, m := range migrations {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version=?`, m.version).Scan(&count); err != nil {
			return fmt.Errorf("migration %d: check: %w", m.version, err)
		}
		if count > 0 {
			continue
		}
		if _, err := db.Exec(m.sql); err != nil {
			return fmt.Errorf("migration %d: %w", m.version, err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, m.version); err != nil {
			return fmt.Errorf("migration %d: record: %w", m.version, err)
		}
	}
	return nil
}

type migration struct {
	version int
	sql     string
}

// migrations is the ordered list of schema changes. Never edit an existing
// entry — add a new one at the end for every schema change.
var migrations = []migration{
	{1, `
		CREATE TABLE IF NOT EXISTS preferences (
			key   TEXT PRIMARY KEY NOT NULL,
			value TEXT NOT NULL
		)
	`},
	{2, `
		CREATE TABLE IF NOT EXISTS frames (
			nas_path    TEXT PRIMARY KEY NOT NULL,
			file_size   INTEGER,
			last_seen   INTEGER,
			cached_at   INTEGER NOT NULL DEFAULT 0,

			object      TEXT NOT NULL DEFAULT '',
			filter      TEXT NOT NULL DEFAULT '',
			exptime     REAL NOT NULL DEFAULT 0,
			gain        REAL NOT NULL DEFAULT 0,
			ccd_temp    REAL NOT NULL DEFAULT 0,
			date_obs    TEXT NOT NULL DEFAULT '',
			telescope   TEXT NOT NULL DEFAULT '',
			instrument  TEXT NOT NULL DEFAULT '',

			frame_type  TEXT NOT NULL DEFAULT 'stacked',

			ra          REAL,
			dec         REAL,
			pixel_scale REAL,
			rotation    REAL,
			wcs_solved  INTEGER NOT NULL DEFAULT 0,

			fwhm        REAL,
			fwhm_unit   TEXT,
			roundness   REAL,
			background  REAL,
			noise       REAL,
			snr         REAL,
			star_count  INTEGER,
			quality_analyzed INTEGER NOT NULL DEFAULT 0,

			approved         INTEGER,
			rejected         INTEGER NOT NULL DEFAULT 0,
			rejection_reason TEXT,
			tags             TEXT,
			notes            TEXT
		)
	`},
	{3, `CREATE INDEX IF NOT EXISTS idx_frames_object     ON frames(object)`},
	{4, `CREATE INDEX IF NOT EXISTS idx_frames_filter     ON frames(filter)`},
	{5, `CREATE INDEX IF NOT EXISTS idx_frames_date_obs   ON frames(date_obs)`},
	{6, `CREATE INDEX IF NOT EXISTS idx_frames_obj_filt   ON frames(object, filter)`},
	{7, `CREATE INDEX IF NOT EXISTS idx_frames_rejected   ON frames(rejected)`},
	{8, `CREATE INDEX IF NOT EXISTS idx_frames_frame_type ON frames(frame_type)`},
	{9, `
		CREATE TABLE IF NOT EXISTS projects (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			name        TEXT    NOT NULL,
			description TEXT    NOT NULL DEFAULT '',
			folder      TEXT    NOT NULL UNIQUE,
			created_at  TEXT    NOT NULL
		)
	`},
	// migration 10: add file_hash for content-based duplicate detection
	{10, `ALTER TABLE frames ADD COLUMN file_hash TEXT`},
	{11, `CREATE INDEX IF NOT EXISTS idx_frames_file_hash ON frames(file_hash)`},
	// migration 12: images the user chose to show in the public gallery
	{12, `ALTER TABLE frames ADD COLUMN public INTEGER NOT NULL DEFAULT 0`},
	// migration 13: why Siril analysis definitively failed for a frame ('' = no failure)
	{13, `ALTER TABLE frames ADD COLUMN analysis_error TEXT NOT NULL DEFAULT ''`},
	// migration 14: project kind ('standard' or 'nightly' = per-night stacking)
	{14, `ALTER TABLE projects ADD COLUMN kind TEXT NOT NULL DEFAULT 'standard'`},
	// migration 15: last stacking form values used in the project (JSON, '' = defaults)
	{15, `ALTER TABLE projects ADD COLUMN stack_options TEXT NOT NULL DEFAULT ''`},
	// migration 16: per-night stacks made by a nightly project
	{16, `
		CREATE TABLE IF NOT EXISTS session_stacks (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			project_id   INTEGER NOT NULL,
			session_key  TEXT    NOT NULL,
			stack_path   TEXT    NOT NULL,
			stack_count  INTEGER NOT NULL DEFAULT 0,
			livetime     REAL    NOT NULL DEFAULT 0,
			subs_deleted INTEGER NOT NULL DEFAULT 0,
			created_at   TEXT    NOT NULL
		)
	`},
	{17, `CREATE INDEX IF NOT EXISTS idx_session_stacks_project ON session_stacks(project_id, session_key)`},
	// migration 18: subs deleted after being stacked, so the importer never
	// copies them back from the telescope (keyed by the 1 MiB prefix hash)
	{18, `
		CREATE TABLE IF NOT EXISTS deleted_subs (
			file_hash  TEXT PRIMARY KEY NOT NULL,
			nas_path   TEXT NOT NULL,
			stack_path TEXT NOT NULL DEFAULT '',
			deleted_at TEXT NOT NULL
		)
	`},
	// migration 19: the stack queue's per-entry state (object × telescope ×
	// filter): the user's "done" mark and the last project made from it
	{19, `
		CREATE TABLE IF NOT EXISTS stack_queue (
			group_key       TEXT PRIMARY KEY NOT NULL,
			object          TEXT NOT NULL DEFAULT '',
			telescope       TEXT NOT NULL DEFAULT '',
			filter          TEXT NOT NULL DEFAULT '',
			done_at         TEXT NOT NULL DEFAULT '',
			done_until      TEXT NOT NULL DEFAULT '',
			last_project_id INTEGER NOT NULL DEFAULT 0
		)
	`},
	// migration 20: frames the project's frame check flagged and the user
	// chose to keep, so they aren't suggested again
	{20, `
		CREATE TABLE IF NOT EXISTS project_kept_frames (
			project_id INTEGER NOT NULL,
			nas_path   TEXT    NOT NULL,
			PRIMARY KEY (project_id, nas_path)
		)
	`},
	// migration 21: manual links between a raster image and the processed FITS
	// it is the picture of (proc_path '-' = never pair it by file name)
	{21, `
		CREATE TABLE IF NOT EXISTS image_links (
			img_path  TEXT PRIMARY KEY NOT NULL,
			proc_path TEXT NOT NULL
		)
	`},
	// migration 22: distances the user set for objects in the Universe view,
	// by target key (universe.Target.Key)
	{22, `
		CREATE TABLE IF NOT EXISTS object_distances (
			object      TEXT PRIMARY KEY NOT NULL,
			distance_ly REAL NOT NULL
		)
	`},
	// migration 23: subs as Eirin's stacker measures them, for the stacking
	// form's frame-filter graphs
	{23, `
		CREATE TABLE IF NOT EXISTS sub_metrics (
			nas_path   TEXT PRIMARY KEY NOT NULL,
			fwhm       REAL    NOT NULL,
			roundness  REAL    NOT NULL,
			background REAL    NOT NULL,
			stars      INTEGER NOT NULL,
			reg_stars  INTEGER NOT NULL
		)
	`},
	// migration 24: how many subs there were when the stack was made
	{24, `ALTER TABLE session_stacks ADD COLUMN subs INTEGER NOT NULL DEFAULT 0`},
	// migrations 25, 26: how many of them couldn't be aligned, and why any were left out
	{25, `ALTER TABLE session_stacks ADD COLUMN unregistered INTEGER NOT NULL DEFAULT 0`},
	{26, `ALTER TABLE session_stacks ADD COLUMN summary TEXT NOT NULL DEFAULT ''`},
	// migrations 27, 28: a stack's total exposure and sub count, from its header
	// (livetime NULL = indexed before it was kept, so not read yet)
	{27, `ALTER TABLE frames ADD COLUMN livetime REAL`},
	{28, `ALTER TABLE frames ADD COLUMN stack_count INTEGER NOT NULL DEFAULT 0`},
}
