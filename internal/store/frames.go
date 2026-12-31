package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	sq "github.com/Masterminds/squirrel"
)

// Frame type constants.
const (
	FrameTypeLight     = "light"
	FrameTypeDark      = "dark"
	FrameTypeFlat      = "flat"
	FrameTypeBias      = "bias"
	FrameTypeStacked   = "stacked"
	FrameTypeProcessed = "processed"
	FrameTypeImage     = "image" // raster non-FITS files (PNG, JPEG, …)
)

// Frame holds all data stored about a single file in the frames table.
// FITS header fields are populated by the indexer; WCS and quality fields are
// filled later by plate-solving and Siril analysis; app metadata is set by the user.
// CachedAt == 0 means FITS data has not yet been indexed for this path.
type Frame struct {
	NasPath  string
	FileSize int64
	LastSeen int64  // unix timestamp
	CachedAt int64  // unix timestamp; 0 = not yet indexed
	FileHash string // SHA-256 of first 1 MiB; empty if not yet computed

	// FITS header
	Object     string
	Filter     string
	ExpTime    float64
	Gain       float64
	CCDTemp    float64
	DateObs    string
	Telescope  string
	Instrument string
	// Livetime is a stack's total exposure in seconds and StackCount the subs
	// in it (LIVETIME, STACKCNT); 0 when the header doesn't say. ExpTime is
	// then one sub's.
	Livetime   float64
	StackCount int

	// Classified frame type (auto-detected on index, can be overridden by user)
	FrameType string

	// Plate solve results (WCS)
	RA         *float64
	Dec        *float64
	PixelScale *float64
	Rotation   *float64
	WCSSolved  bool

	// Quality metrics from Siril
	FWHM            *float64
	FWHMUnit        string
	Roundness       *float64
	Background      *float64
	Noise           *float64
	SNR             *float64
	StarCount       *int64
	QualityAnalyzed bool
	// AnalysisError is why Siril definitively could not analyze this frame
	// (e.g. a damaged file); such frames are skipped until re-analysis is forced.
	AnalysisError string

	// App metadata
	Approved        *bool
	Rejected        bool
	RejectionReason string
	Tags            string // JSON array
	Notes           string

	// Public marks a final image the user wants in the public gallery.
	Public bool
}

// processedWords mark a finished FITS result when one appears as a word in a
// file name ("M31_final.fit", "NGC7000-HERO.fits", "M31Final.fit"). Rasters are
// never processed.
var processedWords = map[string]bool{"processed": true, "final": true, "hero": true}

// IsProcessedName reports whether the file name contains PROCESSED, FINAL or
// HERO as a whole word (any case). Words are split on non-letters and at
// camelCase boundaries, so "unprocessed" doesn't count.
func IsProcessedName(path string) bool {
	name := filepath.Base(path)
	name = strings.TrimSuffix(name, filepath.Ext(name))
	for _, w := range nameWords(name) {
		if processedWords[strings.ToLower(w)] {
			return true
		}
	}
	return false
}

// nameWords splits a file name into words at non-letters and lower→upper
// transitions.
func nameWords(s string) []string {
	var words []string
	var cur []rune
	prevLower := false
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range s {
		switch {
		case !unicode.IsLetter(r):
			flush()
			prevLower = false
			continue
		case unicode.IsUpper(r) && prevLower:
			flush()
		}
		cur = append(cur, r)
		prevLower = unicode.IsLower(r)
	}
	flush()
	return words
}

// ClassifyRasterType is the frame type for a raster (PNG/JPEG/TIFF) file: always
// image. Only FITS files are ever processed (see ClassifyFrameType), whatever a
// picture's name says.
func ClassifyRasterType(path string) string {
	return FrameTypeImage
}

// ClassifyFrameType determines the frame type of a FITS file from its path.
// The parent directory is checked first (folders ending in "_sub" indicate lights),
// then the filename prefix, then processed keywords (see IsProcessedName).
func ClassifyFrameType(nasPath string) string {
	name := filepath.Base(nasPath)
	dir := filepath.Base(filepath.Dir(nasPath))

	if strings.HasSuffix(dir, "_sub") {
		return FrameTypeLight
	}
	switch {
	case strings.HasPrefix(name, "Light"):
		return FrameTypeLight
	case strings.HasPrefix(name, "Dark"):
		return FrameTypeDark
	case strings.HasPrefix(name, "Flat"):
		return FrameTypeFlat
	case strings.HasPrefix(strings.ToLower(name), "bias"):
		return FrameTypeBias
	case IsProcessedName(name):
		return FrameTypeProcessed
	default:
		return FrameTypeStacked
	}
}

// UpsertFrame stores or updates the FITS header fields for a single frame.
// Only the header-derived columns are written; user metadata (rejected, tags, etc.)
// and plate-solve results (wcs_solved=1) are preserved if the row already exists.
// FITS-embedded WCS is stored but will not overwrite a prior plate-solve result.
func (s *Store) UpsertFrame(path string, f Frame) error {
	query, args, err := s.qb.
		Insert("frames").
		Columns("nas_path", "file_size", "last_seen", "cached_at",
			"object", "filter", "exptime", "gain", "ccd_temp", "date_obs",
			"telescope", "instrument", "livetime", "stack_count", "frame_type",
			"ra", "dec", "pixel_scale", "rotation",
			"file_hash").
		Values(path, f.FileSize, f.LastSeen, time.Now().Unix(),
			f.Object, f.Filter, f.ExpTime, f.Gain, f.CCDTemp, f.DateObs,
			f.Telescope, f.Instrument, f.Livetime, f.StackCount, f.FrameType,
			f.RA, f.Dec, f.PixelScale, f.Rotation,
			f.FileHash).
		Suffix(`ON CONFLICT(nas_path) DO UPDATE SET
			file_size=excluded.file_size, last_seen=excluded.last_seen,
			cached_at=excluded.cached_at,
			object=excluded.object, filter=excluded.filter, exptime=excluded.exptime,
			gain=excluded.gain, ccd_temp=excluded.ccd_temp, date_obs=excluded.date_obs,
			telescope=excluded.telescope, instrument=excluded.instrument,
			livetime=excluded.livetime, stack_count=excluded.stack_count,
			frame_type=excluded.frame_type,
			ra=CASE WHEN frames.wcs_solved THEN frames.ra ELSE excluded.ra END,
			dec=CASE WHEN frames.wcs_solved THEN frames.dec ELSE excluded.dec END,
			pixel_scale=CASE WHEN frames.wcs_solved THEN frames.pixel_scale ELSE excluded.pixel_scale END,
			rotation=CASE WHEN frames.wcs_solved THEN frames.rotation ELSE excluded.rotation END,
			file_hash=CASE WHEN excluded.file_hash != '' THEN excluded.file_hash ELSE frames.file_hash END`).
		ToSql()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(query, args...)
	return err
}

// BatchUpsertFrames inserts or updates FITS header data for many frames in a
// single transaction. Only header-derived columns are written; user metadata
// and plate-solve results (wcs_solved=1) are preserved on conflict.
// FITS-embedded WCS is stored but will not overwrite a prior plate-solve result.
// A stored hash is kept: it is the file's as it was imported, which is how
// import knows the original on the telescope, even after Siril solved the copy
// in place.
func (s *Store) BatchUpsertFrames(entries map[string]Frame) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`
		INSERT INTO frames
			(nas_path, file_size, last_seen, cached_at,
			 object, filter, exptime, gain, ccd_temp, date_obs, telescope, instrument,
			 livetime, stack_count,
			 frame_type, ra, dec, pixel_scale, rotation, file_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(nas_path) DO UPDATE SET
			file_size=excluded.file_size, last_seen=excluded.last_seen,
			cached_at=excluded.cached_at,
			object=excluded.object, filter=excluded.filter, exptime=excluded.exptime,
			gain=excluded.gain, ccd_temp=excluded.ccd_temp, date_obs=excluded.date_obs,
			telescope=excluded.telescope, instrument=excluded.instrument,
			livetime=excluded.livetime, stack_count=excluded.stack_count,
			frame_type=excluded.frame_type,
			ra=CASE WHEN frames.wcs_solved THEN frames.ra ELSE excluded.ra END,
			dec=CASE WHEN frames.wcs_solved THEN frames.dec ELSE excluded.dec END,
			pixel_scale=CASE WHEN frames.wcs_solved THEN frames.pixel_scale ELSE excluded.pixel_scale END,
			rotation=CASE WHEN frames.wcs_solved THEN frames.rotation ELSE excluded.rotation END,
			file_hash=CASE WHEN COALESCE(frames.file_hash, '') = '' THEN excluded.file_hash ELSE frames.file_hash END
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now().Unix()
	for path, f := range entries {
		if _, err := stmt.Exec(path, f.FileSize, f.LastSeen, now,
			f.Object, f.Filter, f.ExpTime, f.Gain, f.CCDTemp, f.DateObs,
			f.Telescope, f.Instrument, f.Livetime, f.StackCount, f.FrameType,
			f.RA, f.Dec, f.PixelScale, f.Rotation, f.FileHash); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetFrames retrieves frames for the given file paths. Only paths present in
// the frames table are included in the result. Queries are chunked to stay
// within SQLite's variable limit.
func (s *Store) GetFrames(paths []string) (map[string]Frame, error) {
	result := make(map[string]Frame, len(paths))
	if len(paths) == 0 {
		return result, nil
	}
	const chunkSize = 900
	for i := 0; i < len(paths); i += chunkSize {
		end := i + chunkSize
		if end > len(paths) {
			end = len(paths)
		}
		if err := s.getFramesChunk(paths[i:end], result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// GetAllFramesUnder returns all indexed (cached_at > 0) frames whose path
// starts with rootPath. Results are sorted by object then date_obs.
func (s *Store) GetAllFramesUnder(rootPath string) ([]Frame, error) {
	return s.framesUnder(rootPath, nil)
}

// GetAllPathsUnder returns the path of every frame record under rootPath,
// including rows that were never indexed (cached_at = 0).
func (s *Store) GetAllPathsUnder(rootPath string) ([]string, error) {
	prefix := rootPath
	if len(prefix) > 0 && prefix[len(prefix)-1] != '/' {
		prefix += "/"
	}
	rows, err := s.db.Query(`SELECT nas_path FROM frames WHERE nas_path LIKE ?`, prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		// LIKE treats '_' and '%' in the prefix as wildcards; filter exactly.
		if strings.HasPrefix(p, prefix) {
			paths = append(paths, p)
		}
	}
	return paths, rows.Err()
}

// GetFramesUnderByType returns cached frames of one frame type under rootPath,
// ordered by object then date.
func (s *Store) GetFramesUnderByType(rootPath, frameType string) ([]Frame, error) {
	return s.framesUnder(rootPath, sq.Eq{"frame_type": frameType})
}

// GetCoverageLights returns the non-rejected light frames under rootPath,
// with or without WCS, for the Coverage view.
func (s *Store) GetCoverageLights(rootPath string) ([]Frame, error) {
	return s.framesUnder(rootPath, sq.And{
		sq.Eq{"frame_type": FrameTypeLight},
		sq.Eq{"rejected": 0},
	})
}

// GetRecentLights returns the non-rejected light frames under rootPath whose
// DATE-OBS is on or after since (YYYY-MM-DD, compared as text: DATE-OBS
// values start with the date), for the stack queue.
func (s *Store) GetRecentLights(rootPath, since string) ([]Frame, error) {
	return s.framesUnder(rootPath, sq.And{
		sq.Eq{"frame_type": FrameTypeLight},
		sq.Eq{"rejected": 0},
		sq.GtOrEq{"date_obs": since},
	})
}

// framesUnder returns cached frames under rootPath matching the optional
// extra condition, ordered by object then date.
func (s *Store) framesUnder(rootPath string, extra sq.Sqlizer) ([]Frame, error) {
	prefix := rootPath
	if len(prefix) > 0 && prefix[len(prefix)-1] != '/' {
		prefix += "/"
	}
	cond := sq.And{
		sq.Like{"nas_path": prefix + "%"},
		sq.Gt{"cached_at": 0},
	}
	if extra != nil {
		cond = append(cond, extra)
	}
	query, args, err := s.qb.
		Select(frameColumns...).
		From("frames").
		Where(cond).
		OrderBy("object", "date_obs").
		ToSql()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var frames []Frame
	for rows.Next() {
		_, f, err := scanFrame(rows)
		if err != nil {
			return nil, err
		}
		frames = append(frames, f)
	}
	return frames, rows.Err()
}

// SetFrameHash stores the pre-image hash for a frame that was indexed before
// hashing was introduced. Only updates rows where file_hash is currently empty.
func (s *Store) SetFrameHash(path, hash string) error {
	_, err := s.db.Exec(`UPDATE frames SET file_hash=? WHERE nas_path=? AND (file_hash IS NULL OR file_hash='')`, hash, path)
	return err
}

// SetFrameSizes stores the size of frames that have none yet, by path.
func (s *Store) SetFrameSizes(sizes map[string]int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`UPDATE frames SET file_size=? WHERE nas_path=? AND COALESCE(file_size, 0)=0`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for path, size := range sizes {
		if _, err := stmt.Exec(size, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HasFrame reports whether path has a frame record.
func (s *Store) HasFrame(path string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM frames WHERE nas_path=?`, path).Scan(&n)
	return n > 0, err
}

// FrameCount returns the number of frame records.
func (s *Store) FrameCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM frames`).Scan(&n)
	return n, err
}

// SetFrameType updates the frame_type for the given path. This allows the user
// to manually override the auto-detected type (e.g. to mark a file as "processed").
func (s *Store) SetFrameType(path, frameType string) error {
	_, err := s.db.Exec(`UPDATE frames SET frame_type=? WHERE nas_path=?`, frameType, path)
	return err
}

// RejectFrame marks a file as rejected with an optional reason. If the file
// does not yet have a frame record, one is created with only the rejection data.
func (s *Store) RejectFrame(path, reason string) error {
	_, err := s.db.Exec(`
		INSERT INTO frames (nas_path, rejected, rejection_reason, cached_at)
		VALUES (?, 1, ?, 0)
		ON CONFLICT(nas_path) DO UPDATE SET
			rejected=1, rejection_reason=excluded.rejection_reason
	`, path, reason)
	return err
}

// UnrejectFrame clears the rejection status of a frame.
func (s *Store) UnrejectFrame(path string) error {
	_, err := s.db.Exec(
		`UPDATE frames SET rejected=0, rejection_reason=NULL WHERE nas_path=?`,
		path,
	)
	return err
}

// GetAllRejectedUnder returns all rejected nas_paths that start with rootPath.
func (s *Store) GetAllRejectedUnder(rootPath string) ([]string, error) {
	prefix := rootPath
	if len(prefix) > 0 && prefix[len(prefix)-1] != '/' {
		prefix += "/"
	}
	query, args, err := s.qb.
		Select("nas_path").
		From("frames").
		Where(sq.And{
			sq.Like{"nas_path": prefix + "%"},
			sq.Eq{"rejected": 1},
		}).
		OrderBy("nas_path").
		ToSql()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

// GetAllFrameBasenames returns a set of all file basenames currently in the
// frames table. Used by the importer scan to cheaply filter obvious non-candidates.
func (s *Store) GetAllFrameBasenames() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT nas_path FROM frames`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		result[filepath.Base(p)] = true
	}
	return result, rows.Err()
}

// GetAllFrameHashes returns a set of all non-empty file_hash values currently
// in the frames table. Used by the importer to detect true duplicates by content.
func (s *Store) GetAllFrameHashes() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT file_hash FROM frames WHERE file_hash IS NOT NULL AND file_hash != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		result[h] = true
	}
	return result, rows.Err()
}

// GetFramePathsByHash returns the paths of all frames whose file_hash (the
// SHA-256 of the first 1 MiB) equals hash. A prefix match is not proof of
// identical content; callers must verify before acting destructively.
func (s *Store) GetFramePathsByHash(hash string) ([]string, error) {
	if hash == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT nas_path FROM frames WHERE file_hash = ?`, hash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

// FrameQuality holds quality metrics produced by Siril headless analysis.
type FrameQuality struct {
	FWHM       float64
	FWHMUnit   string // "px" or "arcsec"
	Background float64
	Noise      float64
	SNR        float64 // derived as Background/Noise
	StarCount  int64
}

// SetAnalysisFailed records that Siril definitively cannot analyze a frame, so
// it is no longer offered for analysis. A frame that already has quality
// metrics keeps them and is left untouched.
func (s *Store) SetAnalysisFailed(nasPath, reason string) error {
	_, err := s.db.Exec(`UPDATE frames SET analysis_error=? WHERE nas_path=? AND quality_analyzed=0`, reason, nasPath)
	return err
}

// UpdateFrameQuality persists Siril quality metrics for a frame.
// The row must already exist (frames are created by the indexer).
func (s *Store) UpdateFrameQuality(nasPath string, q FrameQuality) error {
	_, err := s.db.Exec(`
		UPDATE frames SET
			fwhm=?, fwhm_unit=?, background=?, noise=?, snr=?,
			star_count=?, quality_analyzed=1, analysis_error=''
		WHERE nas_path=?
	`, q.FWHM, q.FWHMUnit, q.Background, q.Noise, q.SNR,
		q.StarCount, nasPath)
	return err
}

// WCSResult holds plate-solve coordinates produced by Siril.
type WCSResult struct {
	RA         float64
	Dec        float64
	PixelScale float64 // arcsec/pixel
	Rotation   float64 // degrees
}

// UpdateWCS persists plate-solve results for a frame.
func (s *Store) UpdateWCS(nasPath string, r WCSResult) error {
	_, err := s.db.Exec(`
		UPDATE frames SET
			ra=?, dec=?, pixel_scale=?, rotation=?, wcs_solved=1
		WHERE nas_path=?
	`, r.RA, r.Dec, r.PixelScale, r.Rotation, nasPath)
	return err
}

// SetTelescopeIfEmpty sets a frame's telescope only if it doesn't already
// have one (from a FITS header, a manual edit, or a previous guess), so an
// auto-tagger never clobbers a known-good value. Returns whether it wrote.
func (s *Store) SetTelescopeIfEmpty(nasPath, telescope string) (bool, error) {
	res, err := s.db.Exec(`UPDATE frames SET telescope=? WHERE nas_path=? AND telescope=''`, telescope, nasPath)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteFrame removes a frame record entirely from the database.
func (s *Store) DeleteFrame(path string) error {
	query, args, err := s.qb.
		Delete("frames").
		Where(sq.Eq{"nas_path": path}).
		ToSql()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(query, args...)
	return err
}

// BatchRejectFrames marks multiple frames as rejected in a single transaction.
func (s *Store) BatchRejectFrames(paths []string, reason string) error {
	if len(paths) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`
		INSERT INTO frames (nas_path, rejected, rejection_reason, cached_at)
		VALUES (?, 1, ?, 0)
		ON CONFLICT(nas_path) DO UPDATE SET
			rejected=1, rejection_reason=excluded.rejection_reason
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range paths {
		if _, err := stmt.Exec(p, reason); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// BatchUnrejectFrames clears the rejection status on multiple frames in a single transaction.
func (s *Store) BatchUnrejectFrames(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`UPDATE frames SET rejected=0, rejection_reason=NULL WHERE nas_path=?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range paths {
		if _, err := stmt.Exec(p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetFramesPublic marks (or unmarks) frames as shown in the public gallery,
// in a single transaction. Paths without a frame record are ignored.
func (s *Store) SetFramesPublic(paths []string, public bool) error {
	if len(paths) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`UPDATE frames SET public=? WHERE nas_path=?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	v := 0
	if public {
		v = 1
	}
	for _, p := range paths {
		if _, err := stmt.Exec(v, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// BatchDeleteFrames removes multiple frame records in a single transaction.
func (s *Store) BatchDeleteFrames(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`DELETE FROM frames WHERE nas_path=?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range paths {
		if _, err := stmt.Exec(p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FrameMeta holds user-editable metadata fields that can be overridden in the DB
// without touching the underlying FITS file.
type FrameMeta struct {
	Object    string
	Telescope string
	Filter    string
	DateObs   string
}

// UpdateFrameMeta writes user-supplied metadata into the DB. Only non-empty
// fields are applied; empty strings leave the existing value unchanged.
func (s *Store) UpdateFrameMeta(path string, m FrameMeta) error {
	q := s.qb.Update("frames").Where(sq.Eq{"nas_path": path})
	if m.Object != "" {
		q = q.Set("object", m.Object)
	}
	if m.Telescope != "" {
		q = q.Set("telescope", m.Telescope)
	}
	if m.Filter != "" {
		q = q.Set("filter", m.Filter)
	}
	if m.DateObs != "" {
		q = q.Set("date_obs", m.DateObs)
	}
	query, args, err := q.ToSql()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(query, args...)
	return err
}

// RenameFrame renames the DB key for a frame from oldPath to newPath.
// The physical file must already have been moved by the caller before this is invoked.
func (s *Store) RenameFrame(oldPath, newPath string) error {
	if _, err := s.db.Exec(`UPDATE frames SET nas_path=? WHERE nas_path=?`, newPath, oldPath); err != nil {
		return err
	}
	return renameImageLinks(func(q string, args ...any) error {
		_, err := s.db.Exec(q, args...)
		return err
	}, oldPath, newPath)
}

// GetAtlasIndexFrames returns all indexed stacked and processed frames under
// rootPath. No FITS files are read; WCS comes from the DB (populated by the
// indexer and plate-solver). Frames without WCS are included with nil RA/Dec
// so callers can distinguish un-solved frames from absent entries.
func (s *Store) GetAtlasIndexFrames(rootPath string) ([]Frame, error) {
	prefix := rootPath
	if len(prefix) > 0 && prefix[len(prefix)-1] != '/' {
		prefix += "/"
	}
	query, args, err := s.qb.
		Select(frameColumns...).
		From("frames").
		Where(sq.And{
			sq.Like{"nas_path": prefix + "%"},
			sq.Gt{"cached_at": 0},
			sq.Or{
				sq.Eq{"frame_type": FrameTypeStacked},
				sq.Eq{"frame_type": FrameTypeProcessed},
				sq.Eq{"frame_type": FrameTypeImage},
			},
		}).
		OrderBy("object", "date_obs").
		ToSql()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var frames []Frame
	for rows.Next() {
		_, f, err := scanFrame(rows)
		if err != nil {
			return nil, err
		}
		frames = append(frames, f)
	}
	return frames, rows.Err()
}

// GetObjectForDirectory returns the object name from any indexed light frame
// whose path starts with dirPath. This is used to infer the object for raster
// files (PNG/TIFF) that share the same parent directory as their source lights.
// Returns ("", nil) when no match is found.
func (s *Store) GetObjectForDirectory(dirPath string) (string, error) {
	prefix := dirPath
	if len(prefix) > 0 && prefix[len(prefix)-1] != '/' {
		prefix += "/"
	}
	var obj string
	err := s.db.QueryRow(`
		SELECT object FROM frames
		WHERE nas_path LIKE ? AND cached_at > 0 AND object != ''
		LIMIT 1
	`, prefix+"%").Scan(&obj)
	if err != nil {
		return "", nil // no match is not an error
	}
	return obj, nil
}

// DirMeta holds inherited metadata from existing light frames in a directory.
type DirMeta struct {
	Object     string
	Telescope  string
	Instrument string
	Filter     string
}

// GetDirMeta returns shared metadata from any indexed light frame under dirPath.
// Fields are only populated when the DB has at least one indexed light there.
// Returns zero-value DirMeta (all empty) when no match is found — never an error.
func (s *Store) GetDirMeta(dirPath string) DirMeta {
	prefix := dirPath
	if len(prefix) > 0 && prefix[len(prefix)-1] != '/' {
		prefix += "/"
	}
	var m DirMeta
	_ = s.db.QueryRow(`
		SELECT COALESCE(object,''), COALESCE(telescope,''), COALESCE(instrument,''), COALESCE(filter,'')
		FROM frames
		WHERE nas_path LIKE ? AND cached_at > 0 AND frame_type = 'light'
		LIMIT 1
	`, prefix+"%").Scan(&m.Object, &m.Telescope, &m.Instrument, &m.Filter)
	return m
}

// GetDistinctObjects returns the sorted list of distinct non-empty object values
// for frames of the given frameType under rootPath.
func (s *Store) GetDistinctObjects(rootPath, frameType string) ([]string, error) {
	prefix := rootPath
	if len(prefix) > 0 && prefix[len(prefix)-1] != '/' {
		prefix += "/"
	}
	query, args, err := s.qb.
		Select("DISTINCT object").
		From("frames").
		Where(sq.And{
			sq.Like{"nas_path": prefix + "%"},
			sq.Gt{"cached_at": 0},
			sq.NotEq{"object": ""},
			sq.Eq{"frame_type": frameType},
		}).
		OrderBy("object").
		ToSql()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var objects []string
	for rows.Next() {
		var obj string
		if err := rows.Scan(&obj); err != nil {
			return nil, err
		}
		objects = append(objects, obj)
	}
	return objects, rows.Err()
}

const lightFramesPageSize = 150

// GetLightFramesPaged returns a page of light frames under rootPath filtered to
// the given objects list. Pass offset=0 for the first page. HasMore is true when
// additional rows exist beyond the returned page.
func (s *Store) GetLightFramesPaged(rootPath string, objects []string, offset int) ([]Frame, bool, error) {
	prefix := rootPath
	if len(prefix) > 0 && prefix[len(prefix)-1] != '/' {
		prefix += "/"
	}
	cond := sq.And{
		sq.Like{"nas_path": prefix + "%"},
		sq.Gt{"cached_at": 0},
		sq.Eq{"frame_type": FrameTypeLight},
	}
	if len(objects) > 0 {
		cond = append(cond, sq.Eq{"object": objects})
	}
	query, args, err := s.qb.
		Select(frameColumns...).
		From("frames").
		Where(cond).
		OrderBy("object", "date_obs").
		Limit(uint64(lightFramesPageSize + 1)).
		Offset(uint64(offset)).
		ToSql()
	if err != nil {
		return nil, false, err
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var frames []Frame
	for rows.Next() {
		_, f, err := scanFrame(rows)
		if err != nil {
			return nil, false, err
		}
		frames = append(frames, f)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(frames) > lightFramesPageSize
	if hasMore {
		frames = frames[:lightFramesPageSize]
	}
	return frames, hasMore, nil
}

func (s *Store) getFramesChunk(paths []string, out map[string]Frame) error {
	query, args, err := s.qb.
		Select(frameColumns...).
		From("frames").
		Where(sq.Eq{"nas_path": paths}).
		ToSql()
	if err != nil {
		return err
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		path, f, err := scanFrame(rows)
		if err != nil {
			return err
		}
		out[path] = f
	}
	return rows.Err()
}

// frameColumns are the columns scanFrame reads, in its order.
var frameColumns = []string{
	"nas_path", "file_size", "last_seen", "cached_at", "file_hash",
	"object", "filter", "exptime", "gain", "ccd_temp", "date_obs", "telescope", "instrument",
	"livetime", "stack_count",
	"frame_type",
	"ra", "dec", "pixel_scale", "rotation", "wcs_solved",
	"fwhm", "fwhm_unit", "roundness", "background", "noise", "snr", "star_count", "quality_analyzed", "analysis_error",
	"approved", "rejected", "rejection_reason", "tags", "notes", "public",
}

// scanFrame reads a row of frameColumns.
func scanFrame(rows *sql.Rows) (string, Frame, error) {
	var (
		path     string
		fileSize sql.NullInt64
		lastSeen sql.NullInt64
		cachedAt int64
		fileHash sql.NullString

		object, filter, dateObs, telescope, instrument string
		exptime, gain, ccdTemp                         float64
		livetime                                       sql.NullFloat64
		stackCount                                     int
		frameType                                      string

		ra, dec, pixScale, rotation             sql.NullFloat64
		wcsSolved                               int64
		fwhm, roundness, background, noise, snr sql.NullFloat64
		fwhmUnit                                sql.NullString
		starCount                               sql.NullInt64
		qualityAnalyzed                         int64
		analysisError                           string

		approved        sql.NullInt64
		rejected        int64
		rejectionReason sql.NullString
		tags, notes     sql.NullString
		public          int64
	)

	err := rows.Scan(
		&path, &fileSize, &lastSeen, &cachedAt, &fileHash,
		&object, &filter, &exptime, &gain, &ccdTemp, &dateObs, &telescope, &instrument,
		&livetime, &stackCount,
		&frameType,
		&ra, &dec, &pixScale, &rotation, &wcsSolved,
		&fwhm, &fwhmUnit, &roundness, &background, &noise, &snr, &starCount, &qualityAnalyzed, &analysisError,
		&approved, &rejected, &rejectionReason, &tags, &notes, &public,
	)
	if err != nil {
		return "", Frame{}, err
	}

	f := Frame{
		NasPath:         path,
		CachedAt:        cachedAt,
		FileHash:        fileHash.String,
		Object:          object,
		Filter:          filter,
		ExpTime:         exptime,
		Gain:            gain,
		CCDTemp:         ccdTemp,
		DateObs:         dateObs,
		Telescope:       telescope,
		Instrument:      instrument,
		Livetime:        livetime.Float64,
		StackCount:      stackCount,
		FrameType:       frameType,
		WCSSolved:       wcsSolved != 0,
		QualityAnalyzed: qualityAnalyzed != 0,
		AnalysisError:   analysisError,
		Rejected:        rejected != 0,
		Public:          public != 0,
	}
	if fileSize.Valid {
		f.FileSize = fileSize.Int64
	}
	if lastSeen.Valid {
		f.LastSeen = lastSeen.Int64
	}
	if ra.Valid {
		v := ra.Float64
		f.RA = &v
	}
	if dec.Valid {
		v := dec.Float64
		f.Dec = &v
	}
	if pixScale.Valid {
		v := pixScale.Float64
		f.PixelScale = &v
	}
	if rotation.Valid {
		v := rotation.Float64
		f.Rotation = &v
	}
	if fwhm.Valid {
		v := fwhm.Float64
		f.FWHM = &v
	}
	if fwhmUnit.Valid {
		f.FWHMUnit = fwhmUnit.String
	}
	if roundness.Valid {
		v := roundness.Float64
		f.Roundness = &v
	}
	if background.Valid {
		v := background.Float64
		f.Background = &v
	}
	if noise.Valid {
		v := noise.Float64
		f.Noise = &v
	}
	if snr.Valid {
		v := snr.Float64
		f.SNR = &v
	}
	if starCount.Valid {
		f.StarCount = &starCount.Int64
	}
	if approved.Valid {
		v := approved.Int64 != 0
		f.Approved = &v
	}
	if rejectionReason.Valid {
		f.RejectionReason = rejectionReason.String
	}
	if tags.Valid {
		f.Tags = tags.String
	}
	if notes.Valid {
		f.Notes = notes.String
	}

	return path, f, nil
}

// LightExposure is what the Universe view needs of a light frame.
type LightExposure struct {
	Object  string
	ExpTime float64 // seconds
	DateObs string
}

// GetLightExposures returns the object, exposure and date of every
// non-rejected light frame under rootPath (a lean query: there may be tens
// of thousands).
func (s *Store) GetLightExposures(rootPath string) ([]LightExposure, error) {
	prefix := rootPath
	if len(prefix) > 0 && prefix[len(prefix)-1] != '/' {
		prefix += "/"
	}
	rows, err := s.db.Query(
		`SELECT object, exptime, date_obs FROM frames
		 WHERE frame_type = ? AND rejected = 0 AND cached_at > 0 AND nas_path LIKE ?`,
		FrameTypeLight, prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LightExposure
	for rows.Next() {
		var l LightExposure
		var obj, date sql.NullString
		var exp sql.NullFloat64
		if err := rows.Scan(&obj, &exp, &date); err != nil {
			return nil, err
		}
		l.Object, l.ExpTime, l.DateObs = obj.String, exp.Float64, date.String
		out = append(out, l)
	}
	return out, rows.Err()
}
