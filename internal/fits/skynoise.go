package fits

import (
	"errors"
	"math"
	"slices"
)

// SkyNoise measures how uncertain a star's brightness is in an image because
// of its background: the spread (standard deviation) of the summed light in
// circles of radius pixels on empty sky, each less the sky around it. Unlike
// the difference between neighbouring pixels, which resampling smooths away, it
// tells how deep a stack really is. It uses the green channel of a colour image
// and only its middle, which every frame of a stack covers. Values are in units
// of the full scale for integer images (0 to 1, as Siril reads them).
func SkyNoise(path string, radius float64) (float64, error) {
	ph, px, err := readPixels(path)
	if err != nil {
		return 0, err
	}
	if len(ph.axes) < 2 {
		return 0, errors.New("not an image")
	}
	w, h := ph.axes[0], ph.axes[1]
	if len(ph.axes) > 2 && ph.axes[2] == 3 {
		px = px[w*h:]
	}
	noise, err := skyNoise(px[:w*h], w, h, radius)
	if ph.bitpix > 0 {
		noise /= math.Exp2(float64(ph.bitpix)) - 1
	}
	return noise, err
}

// Of SkyNoise: how many places it looks at, the fewest it needs, and how far
// above the sky (in sigmas) a pixel means there is a star.
const (
	skySpots    = 4000
	minSkySpots = 200
	starSigmas  = 8
)

func skyNoise(px []float32, w, h int, radius float64) (float64, error) {
	radius = max(radius, 1.5)
	inner, outer := 2*radius, 3.25*radius
	r := int(math.Ceil(outer))
	var in, ring []int // offsets from the centre
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			switch d := math.Hypot(float64(x), float64(y)); {
			case d <= radius:
				in = append(in, y*w+x)
			case d > inner && d <= outer:
				ring = append(ring, y*w+x)
			}
		}
	}
	x0, y0 := max(w/5, r), max(h/5, r)
	x1, y1 := min(w-w/5, w-r), min(h-h/5, h-r)
	if x1 <= x0 || y1 <= y0 {
		return 0, errors.New("the image is too small")
	}
	step := max(1, int(math.Sqrt(float64((x1-x0)*(y1-y0))/skySpots)))
	var sums []float64
	sky := make([]float64, len(ring))
	for y := y0; y < y1; y += step {
	spots:
		for x := x0; x < x1; x += step {
			at := y*w + x
			for i, o := range ring {
				v := float64(px[at+o])
				if v == 0 || math.IsNaN(v) { // no data there
					continue spots
				}
				sky[i] = v
			}
			level, sigma := medianSpread(sky)
			limit := level + starSigmas*sigma
			if sky[len(sky)-1] > limit { // sorted
				continue
			}
			sum := 0.0
			for _, o := range in {
				v := float64(px[at+o])
				if v == 0 || math.IsNaN(v) || v > limit {
					continue spots
				}
				sum += v - level
			}
			sums = append(sums, sum)
		}
	}
	if len(sums) < minSkySpots {
		return 0, errors.New("not enough empty sky")
	}
	_, noise := medianSpread(sums)
	return noise, nil
}

// medianSpread sorts v and returns its median and its standard deviation, from
// the median absolute deviation.
func medianSpread(v []float64) (median, sigma float64) {
	slices.Sort(v)
	median = v[len(v)/2]
	d := make([]float64, len(v))
	for i, x := range v {
		d[i] = math.Abs(x - median)
	}
	slices.Sort(d)
	return median, 1.4826 * d[len(d)/2]
}
