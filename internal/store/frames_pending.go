package store

import (
	"sort"

	sq "github.com/Masterminds/squirrel"
)

// Lists of frames that still need work done on them in the background: Siril
// analysis (see internal/app/autoanalyze*.go), and the header pointing and
// total exposure of frames indexed before they were kept.

// GetFramesToAnalyze returns the non-rejected light, stacked and processed
// frames under rootPath with neither Siril metrics nor a recorded analysis
// failure, newest first (recent nights matter most). Callers skip raster
// files.
func (s *Store) GetFramesToAnalyze(rootPath string) ([]Frame, error) {
	frames, err := s.framesUnder(rootPath, sq.And{
		sq.Eq{"frame_type": []string{FrameTypeLight, FrameTypeStacked, FrameTypeProcessed}},
		sq.Eq{"rejected": 0},
		sq.Eq{"quality_analyzed": 0},
		sq.Eq{"analysis_error": ""},
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(frames, func(i, j int) bool {
		if frames[i].DateObs != frames[j].DateObs {
			return frames[i].DateObs > frames[j].DateObs
		}
		return frames[i].NasPath < frames[j].NasPath
	})
	return frames, nil
}

// GetUnplacedFrames returns the frames under rootPath that have no position
// at all (no stored RA/Dec and no plate solve).
func (s *Store) GetUnplacedFrames(rootPath string) ([]Frame, error) {
	return s.framesUnder(rootPath, sq.And{
		sq.Eq{"wcs_solved": 0},
		sq.Or{sq.Eq{"ra": nil}, sq.Eq{"dec": nil}, sq.And{sq.Eq{"ra": 0}, sq.Eq{"dec": 0}}},
	})
}

// SetPointing stores where a frame's header says the telescope pointed, if
// the frame still has no position (a plate solve or another position wins).
func (s *Store) SetPointing(path string, ra, dec float64) error {
	_, err := s.db.Exec(`UPDATE frames SET ra=?, dec=?
		WHERE nas_path=? AND wcs_solved=0 AND (ra IS NULL OR dec IS NULL OR (ra=0 AND dec=0))`,
		ra, dec, path)
	return err
}

// GetFramesNearEquator returns the plate-solved frames under rootPath with a
// declination from 0 to 1°: versions before 2.10.0 stored -0° 30' as +0.5°.
func (s *Store) GetFramesNearEquator(rootPath string) ([]Frame, error) {
	return s.framesUnder(rootPath, sq.And{sq.Eq{"wcs_solved": 1}, sq.Gt{"dec": 0}, sq.Lt{"dec": 1}})
}

// NegateDec turns a frame's declination, still dec, into -dec.
func (s *Store) NegateDec(path string, dec float64) error {
	_, err := s.db.Exec(`UPDATE frames SET dec=-dec WHERE nas_path=? AND dec=?`, path, dec)
	return err
}

// GetFramesWithoutLivetime returns the stacked and processed frames under
// rootPath whose total exposure was never read from their header.
func (s *Store) GetFramesWithoutLivetime(rootPath string) ([]Frame, error) {
	return s.framesUnder(rootPath, sq.And{
		sq.Eq{"frame_type": []string{FrameTypeStacked, FrameTypeProcessed}},
		sq.Eq{"livetime": nil},
	})
}

// SetLivetime stores a stack's total exposure (seconds) and sub count, 0 when
// its header doesn't say.
func (s *Store) SetLivetime(path string, livetime float64, stackCount int) error {
	_, err := s.db.Exec(`UPDATE frames SET livetime=?, stack_count=? WHERE nas_path=?`, livetime, stackCount, path)
	return err
}
