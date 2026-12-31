package stacking

import (
	"fmt"
	"path/filepath"

	"github.com/hawawa4/eirin/internal/fits"
)

// Pixel sizes a camera can have, in µm.
const minPixelUm, maxPixelUm = 0.5, 50.0

func plausiblePixel(um float64) bool { return um >= minPixelUm && um <= maxPixelUm }

// opticsFix returns the commands that make the loaded stack (file) safe to
// plate-solve and save, to run between "load" and "platesolve".
//
// When an image without XBINNING is solved and saved, Siril 1.4.4 divides its
// pixel size by the unset binning, 2³¹: 2.9 µm becomes 1.35e-9. The next solve
// of that file then looks for a field of 0° down to any magnitude, and takes
// all the memory there is. eirin-stack wrote no XBINNING up to 2.12.3. So the
// binning is always set, and a pixel size broken that way is worked out again
// from the plate solution; without one, the file is refused.
func opticsFix(file string) ([]string, error) {
	h, err := fits.ReadFITSHeader(file)
	if err != nil {
		return setBoth("BINNING", "1"), nil // Siril says what is wrong with it
	}
	cmds := setBoth("BINNING", fmt.Sprint(max(1, h.XBinning)))
	if _, given := h.Extra["XPIXSZ"]; !given {
		return cmds, nil // Siril uses its own setting
	}
	size := extraFloat(h.Extra, "XPIXSZ")
	if plausiblePixel(size) {
		return cmds, nil
	}
	const arcsecPerMilliradian = 206.26481
	if solved := h.PixelScale * h.FocalLen / arcsecPerMilliradian; plausiblePixel(solved) {
		return append(cmds, setBoth("PIXSZ", fmt.Sprintf("%.4f", solved))...), nil
	}
	return nil, fmt.Errorf("%s has an impossible pixel size in its header (XPIXSZ = %g µm), so it can't be plate-solved", filepath.Base(file), size)
}

// setBoth sets the X and Y cards of key.
func setBoth(key, value string) []string {
	return []string{"update_key X" + key + " " + value, "update_key Y" + key + " " + value}
}
