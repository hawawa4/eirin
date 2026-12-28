package stacking

import (
	"math"
	"sort"
)

// MosaicFraction is how far (as a fraction of the field's short side) the
// subs' pointings must spread from their centre for the subs to count as a
// mosaic. Dithering and drift move a Seestar by a few arcminutes; the panels
// of even a two-panel mosaic sit ~0.4 field from the centre. eirin-stack's
// own auto framing (stacker/src/mosaic.rs) uses the same rule.
const MosaicFraction = 0.25

// Pointing is where one sub points (degrees, J2000).
type Pointing struct{ RA, Dec float64 }

// MosaicSpread describes how far a set of subs' pointings spread.
type MosaicSpread struct {
	Pointings int     `json:"pointings"` // subs with a position
	SpreadDeg float64 `json:"spreadDeg"` // the 95th percentile of their distances from the centre
	FieldDeg  float64 `json:"fieldDeg"`  // the field's short side
	Mosaic    bool    `json:"mosaic"`
}

// DetectMosaic tells whether subs pointing at ps form a mosaic, for a field
// whose short side is fieldDeg. The centre is the median pointing and the
// spread the 95th percentile of the distances, so a few stray subs (a
// slewing frame, a bad solve) don't make a mosaic. Fewer than 4 positions, or
// an unknown field, is never a mosaic.
func DetectMosaic(ps []Pointing, fieldDeg float64) MosaicSpread {
	s := MosaicSpread{Pointings: len(ps), FieldDeg: fieldDeg}
	if len(ps) < 4 || fieldDeg <= 0 {
		return s
	}
	ras := make([]float64, len(ps))
	decs := make([]float64, len(ps))
	// RA is taken around the first pointing so a field across 0h has no jump.
	ref := ps[0].RA
	for i, p := range ps {
		ras[i] = ref + math.Remainder(p.RA-ref, 360)
		decs[i] = p.Dec
	}
	c := Pointing{RA: median(ras), Dec: median(decs)}
	d := make([]float64, len(ps))
	for i, p := range ps {
		d[i] = separationDeg(c, p)
	}
	sort.Float64s(d)
	s.SpreadDeg = d[int(math.Ceil(0.95*float64(len(d))))-1]
	s.Mosaic = s.SpreadDeg > MosaicFraction*fieldDeg
	return s
}

func median(v []float64) float64 {
	w := append([]float64(nil), v...)
	sort.Float64s(w)
	n := len(w)
	if n%2 == 1 {
		return w[n/2]
	}
	return (w[n/2-1] + w[n/2]) / 2
}

// separationDeg is the angle between two sky positions (haversine).
func separationDeg(a, b Pointing) float64 {
	const r = math.Pi / 180
	dra := (b.RA - a.RA) * r
	ddec := (b.Dec - a.Dec) * r
	h := math.Sin(ddec/2)*math.Sin(ddec/2) + math.Cos(a.Dec*r)*math.Cos(b.Dec*r)*math.Sin(dra/2)*math.Sin(dra/2)
	return 2 * math.Asin(math.Min(1, math.Sqrt(h))) / r
}
