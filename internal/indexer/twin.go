package indexer

import (
	"path/filepath"
	"strings"
)

// FITSTwins returns the paths a FITS file would have if rasterPath is an
// export of it (Siril's "save as PNG/JPEG/TIFF" next to the FITS): same folder,
// same name, a FITS extension.
func FITSTwins(rasterPath string) []string {
	stem := strings.TrimSuffix(rasterPath, filepath.Ext(rasterPath))
	return []string{stem + ".fit", stem + ".fits", stem + ".FIT", stem + ".FITS"}
}

// ExportedTwins returns the raster files among paths whose FITS twin is in
// paths too: the same picture twice. The Sky Atlas shows the FITS (it carries
// the WCS) and drops these.
func ExportedTwins(paths []string) map[string]bool {
	present := make(map[string]bool, len(paths))
	for _, p := range paths {
		present[p] = true
	}
	out := map[string]bool{}
	for _, p := range paths {
		if !IsRasterFile(p) {
			continue
		}
		for _, twin := range FITSTwins(p) {
			if present[twin] {
				out[p] = true
				break
			}
		}
	}
	return out
}
