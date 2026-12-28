package store

// normalizedObject is universe.NormalizeName in SQL: the key under which a
// frame's object name has a user distance when the catalog doesn't know it.
const normalizedObject = `lower(replace(replace(replace(trim(object), ' ', ''), '_', ''), '-', ''))`

// GetObjectDistances returns the distances (light years) the user set, by
// Universe target key.
func (s *Store) GetObjectDistances() (map[string]float64, error) {
	rows, err := s.db.Query(`SELECT object, distance_ly FROM object_distances`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var k string
		var d float64
		if err := rows.Scan(&k, &d); err != nil {
			return nil, err
		}
		out[k] = d
	}
	return out, rows.Err()
}

// SetObjectDistance stores the user's distance for a target key; ly <= 0
// forgets it (the catalog's, if any, applies again).
func (s *Store) SetObjectDistance(key string, ly float64) error {
	if ly <= 0 {
		_, err := s.db.Exec(`DELETE FROM object_distances WHERE object = ?`, key)
		return err
	}
	_, err := s.db.Exec(
		`INSERT INTO object_distances (object, distance_ly) VALUES (?, ?)
		 ON CONFLICT(object) DO UPDATE SET distance_ly = excluded.distance_ly`, key, ly)
	return err
}
