package store

// NoProc is the image_links value that means "this image is deliberately not
// linked to any FITS": automatic pairing by file name skips it.
const NoProc = "-"

// GetImageLinks returns the manual links between final images: raster path →
// the processed FITS it is the picture of (NoProc = unlinked on purpose).
// Links whose files are gone are harmless: the pairing ignores them.
func (s *Store) GetImageLinks() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT img_path, proc_path FROM image_links`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var img, proc string
		if err := rows.Scan(&img, &proc); err != nil {
			return nil, err
		}
		out[img] = proc
	}
	return out, rows.Err()
}

// SetImageLink links the raster image imgPath to the processed FITS procPath
// (or, with NoProc, keeps it from being paired automatically). Any earlier
// link of either file is replaced.
func (s *Store) SetImageLink(imgPath, procPath string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if procPath != NoProc {
		// A FITS has one picture: another image that pointed at it is let go.
		if _, err := tx.Exec(`DELETE FROM image_links WHERE proc_path = ?`, procPath); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(
		`INSERT INTO image_links (img_path, proc_path) VALUES (?, ?)
		 ON CONFLICT(img_path) DO UPDATE SET proc_path = excluded.proc_path`,
		imgPath, procPath,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearImageLink forgets the manual link (or unlink) of a raster image, so it
// is paired by file name again.
func (s *Store) ClearImageLink(imgPath string) error {
	_, err := s.db.Exec(`DELETE FROM image_links WHERE img_path = ?`, imgPath)
	return err
}

// renameImageLinks follows a renamed file in image_links (either side).
func renameImageLinks(exec func(string, ...any) error, oldPath, newPath string) error {
	if err := exec(`UPDATE image_links SET img_path = ? WHERE img_path = ?`, newPath, oldPath); err != nil {
		return err
	}
	return exec(`UPDATE image_links SET proc_path = ? WHERE proc_path = ?`, newPath, oldPath)
}

// rewriteImageLinkPrefix moves the paths in image_links from under oldPrefix
// to under newPrefix (RewriteRoot), dropping links outside the old root.
func rewriteImageLinkPrefix(exec func(string, ...any) error, oldPrefix, newPrefix string, oldLen int) error {
	if err := exec(`DELETE FROM image_links WHERE substr(img_path, 1, ?) <> ?`, oldLen, oldPrefix); err != nil {
		return err
	}
	if oldPrefix == newPrefix {
		return nil
	}
	if err := exec(`UPDATE image_links SET img_path = ? || substr(img_path, ?)`, newPrefix, oldLen+1); err != nil {
		return err
	}
	return exec(
		`UPDATE image_links SET proc_path = ? || substr(proc_path, ?)
		 WHERE proc_path <> ? AND substr(proc_path, 1, ?) = ?`,
		newPrefix, oldLen+1, NoProc, oldLen, oldPrefix,
	)
}
