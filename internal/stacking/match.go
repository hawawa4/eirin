package stacking

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/hawawa4/eirin/internal/fits"
)

// Merging by noise. Siril can't do it well by itself: its noise weighting is
// ignored with -overlap_norm, it measures the difference between neighbouring
// pixels, which is smoothed away to a different degree in every stack, and its
// additive + scaling normalisation takes each stack's scale from the spread of
// its background, so a night with a strong gradient is shrunk, looks clean and
// gets too much weight. So the stacks are first brought to the same brightness,
// measured on the stars they have in common, and then weighted by 1/noise² of a
// star's brightness (fits.SkyNoise). Siril takes the weights from STACKCNT
// (-weight=nbstack), which is set on the local copies.
//
// Measured on five targets of 2 to 5 nights, against the best possible weights:
// 0 to 3% of the signal-to-noise ratio lost; 2 to 26% with weights by number of
// subs, up to 14% with Siril's noise.

const (
	// matchArcsec is how far apart a star may be in two solved stacks.
	matchArcsec = 4.0
	// minCommonStars is how many stars two stacks need in common.
	minCommonStars = 10
	// maxMatchStars limits the stars Siril lists per stack.
	maxMatchStars = 1000
	// noiseArcsec is the radius noise is measured in: about a star's light.
	noiseArcsec = 10.0
	// weightScale is the weight of the best stack; the others get less.
	weightScale = 10000
)

// matchedStar is a star of a plate-solved stack, from Siril's star list.
type matchedStar struct{ ra, dec, mag float64 }

// stackLevel is what one stack looks like, measured on its own pixels.
type stackLevel struct {
	stars    []matchedStar // unsaturated ones, by dec
	arcsecPx float64       // pixel size
	noise    float64       // of a star's brightness, from the background
}

// parseStarList reads the star list findstar -out= writes. Stars without a
// position (the image isn't solved) and saturated ones are left out.
func parseStarList(text string) (stars []matchedStar, arcsecPx float64) {
	// star# layer B A beta X Y FWHMx[px] FWHMy[px] FWHMx["] FWHMy["] angle RMSE mag Sat Profile RA Dec
	const fwhmPx, fwhmArcsec, mag, sat, ra, dec, columns = 7, 9, 13, 14, 16, 17, 18
	num := func(s string) float64 {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return math.NaN()
		}
		return v
	}
	var sizes []float64
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) != columns || strings.HasPrefix(f[0], "#") {
			continue
		}
		s := matchedStar{ra: num(f[ra]), dec: num(f[dec]), mag: num(f[mag])}
		if math.IsNaN(s.ra) || math.IsNaN(s.dec) || math.IsNaN(s.mag) || (s.ra == 0 && s.dec == 0) {
			continue
		}
		if size := num(f[fwhmArcsec]) / num(f[fwhmPx]); size > 0 && !math.IsInf(size, 0) {
			sizes = append(sizes, size)
		}
		if f[sat] == "0" {
			stars = append(stars, s)
		}
	}
	if len(sizes) == 0 {
		return nil, 0
	}
	sort.Slice(stars, func(i, j int) bool { return stars[i].dec < stars[j].dec })
	return stars, median(sizes)
}

// brightnessRatio is how many times brighter the stars of a are than the same
// stars in b, and how many stars that comes from.
func brightnessRatio(a, b []matchedStar) (float64, int) {
	const tol = matchArcsec / 3600
	var diffs []float64
	for _, s := range a {
		cos := math.Cos(s.dec * math.Pi / 180)
		best, mag := tol, math.NaN()
		for i := sort.Search(len(b), func(i int) bool { return b[i].dec >= s.dec-tol }); i < len(b) && b[i].dec <= s.dec+tol; i++ {
			dra := math.Remainder(b[i].ra-s.ra, 360) * cos
			if d := math.Hypot(dra, b[i].dec-s.dec); d < best {
				best, mag = d, b[i].mag
			}
		}
		if !math.IsNaN(mag) {
			diffs = append(diffs, s.mag-mag)
		}
	}
	if len(diffs) == 0 {
		return 0, 0
	}
	return math.Pow(10, -0.4*median(diffs)), len(diffs)
}

// matchLevels gives, per stack, the factor that brings it to the brightness of
// the faintest one (never above 1, so nothing clips) and its weight. ok is
// false when the stacks can't all be compared.
func matchLevels(levels []stackLevel) (factors []float64, weights []int, ok bool) {
	n := len(levels)
	first := 0
	for i, l := range levels {
		if l.noise <= 0 || l.arcsecPx <= 0 {
			return nil, nil, false
		}
		if len(l.stars) > len(levels[first].stars) {
			first = i
		}
	}
	// Each stack is compared with the already placed one it shares most stars
	// with, so panels of a mosaic only need to overlap their neighbours.
	level := make([]float64, n)
	level[first] = 1
	for range n - 1 {
		best, at, value := minCommonStars-1, -1, 0.0
		for i := range levels {
			if level[i] != 0 {
				continue
			}
			for j := range levels {
				if level[j] == 0 {
					continue
				}
				if r, common := brightnessRatio(levels[i].stars, levels[j].stars); common > best {
					best, at, value = common, i, r*level[j]
				}
			}
		}
		if at < 0 {
			return nil, nil, false
		}
		level[at] = value
	}
	// A star's light is a sum over pixels, as is the noise; the merge averages
	// pixel values. On bigger pixels the same star makes brighter pixels.
	lowest, top := math.Inf(1), 0.0
	pixel, precision := make([]float64, n), make([]float64, n)
	for i, l := range levels {
		pixel[i] = level[i] * l.arcsecPx * l.arcsecPx
		lowest = min(lowest, pixel[i])
		precision[i] = math.Pow(level[i]/l.noise, 2)
		top = max(top, precision[i])
	}
	factors, weights = make([]float64, n), make([]int, n)
	for i := range levels {
		factors[i] = lowest / pixel[i]
		weights[i] = max(1, int(math.Round(weightScale*precision[i]/top)))
	}
	return factors, weights, true
}

// matchStacks brings the n plate-solved stacks of seq to the same brightness
// and writes each one's weight into it, as its STACKCNT. It reports false,
// leaving them as they were, when they can't be compared.
func (p *pipeline) matchStacks(seq string, n int) (bool, error) {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("%s%05d", seq, i+1)
	}
	list := func(name string) string { return filepath.Join(p.proc, name+".lst") }
	cmds := []string{"cd " + quote(p.proc)}
	for _, name := range names {
		cmds = append(cmds, "load "+name, "fmul 1", "save "+name, // 32 bits, whatever it was
			fmt.Sprintf("findstar %s -maxstars=%d", quote("-out="+list(name)), maxMatchStars))
	}
	if err := p.run("Comparing the stacks", cmds, nil); err != nil {
		return false, p.notFatal(err)
	}
	levels := make([]stackLevel, n)
	for i, name := range names {
		if err := p.ctx.Err(); err != nil {
			return false, err
		}
		text, err := os.ReadFile(list(name))
		if err != nil {
			return false, nil
		}
		l := &levels[i]
		if l.stars, l.arcsecPx = parseStarList(string(text)); l.arcsecPx <= 0 {
			return false, nil
		}
		file := FindFITS(p.proc, name)
		if l.noise, err = fits.SkyNoise(file, noiseArcsec/l.arcsecPx); err != nil {
			p.h.line(fmt.Sprintf("Noise of %s: %v", filepath.Base(file), err))
			return false, nil
		}
	}
	factors, weights, ok := matchLevels(levels)
	if !ok {
		return false, nil
	}
	cmds = cmds[:1]
	total := 0
	for i, name := range names {
		total += weights[i]
		cmds = append(cmds, "load "+name, fmt.Sprintf("fmul %.8f", factors[i]),
			fmt.Sprintf("update_key %s %d", keyStackCount, weights[i]), "save "+name)
	}
	if err := p.run("Matching the stacks' brightness", cmds, nil); err != nil {
		return false, err // some may be changed already: not a merge to go on with
	}
	for i, w := range weights {
		p.h.line(fmt.Sprintf("Weight of stack %d: %.1f%%", i+1, 100*float64(w)/float64(total)))
	}
	return true, nil
}

// notFatal drops a failed step's error, but not a cancellation or a Siril that
// doesn't run.
func (p *pipeline) notFatal(err error) error {
	var step *StepError
	if p.ctx.Err() == nil && errors.As(err, &step) {
		return nil
	}
	return err
}
