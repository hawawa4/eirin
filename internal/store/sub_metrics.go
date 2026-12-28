package store

import "strings"

// SubMetrics is one sub as Eirin's stacker measures it (nativestack.Measure).
// It is kept apart from the frame's Siril metrics: the two programs measure
// differently, and the stacking form needs the stacker's own numbers.
type SubMetrics struct {
	NasPath    string
	FWHM       float64
	Roundness  float64
	Background float64
	Stars      int
	RegStars   int
}

// SaveSubMetrics records measurements, replacing older ones of the same subs.
func (s *Store) SaveSubMetrics(ms []SubMetrics) error {
	if len(ms) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, m := range ms {
		if _, err := tx.Exec(
			`INSERT OR REPLACE INTO sub_metrics (nas_path, fwhm, roundness, background, stars, reg_stars)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			m.NasPath, m.FWHM, m.Roundness, m.Background, m.Stars, m.RegStars); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetSubMetrics returns the measurements known for paths, by path.
func (s *Store) GetSubMetrics(paths []string) (map[string]SubMetrics, error) {
	out := make(map[string]SubMetrics, len(paths))
	const chunk = 900
	for i := 0; i < len(paths); i += chunk {
		part := paths[i:min(i+chunk, len(paths))]
		args := make([]any, len(part))
		for j, p := range part {
			args[j] = p
		}
		if err := s.subMetricsChunk(args, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) subMetricsChunk(args []any, out map[string]SubMetrics) error {
	rows, err := s.db.Query(
		`SELECT nas_path, fwhm, roundness, background, stars, reg_stars FROM sub_metrics
		 WHERE nas_path IN (?`+strings.Repeat(",?", len(args)-1)+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var m SubMetrics
		if err := rows.Scan(&m.NasPath, &m.FWHM, &m.Roundness, &m.Background, &m.Stars, &m.RegStars); err != nil {
			return err
		}
		out[m.NasPath] = m
	}
	return rows.Err()
}
