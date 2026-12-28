// Package universe places the user's pictures in 3-D for the Universe view:
// galactic coordinates, the catalog object (and its distance) behind each
// picture, and the grouping of several pictures of one object into a target.
// It is pure: no Wails, no database.
package universe

import "math"

// eqToGal is the J2000 equatorial → galactic rotation matrix (Hipparcos,
// ESA 1997, vol. 1 §1.5.3): rows are the galactic x (toward the Galactic
// Center), y (toward l = 90°) and z (north galactic pole) axes in ICRS.
var eqToGal = [3][3]float64{
	{-0.0548755604, -0.8734370902, -0.4838350155},
	{+0.4941094279, -0.4448296300, +0.7469822445},
	{-0.8676661490, -0.1980763734, +0.4559837762},
}

// Galactic converts J2000 RA/Dec (degrees) to galactic longitude l in
// [0, 360) and latitude b in [-90, 90], both in degrees.
func Galactic(ra, dec float64) (l, b float64) {
	r, d := ra*math.Pi/180, dec*math.Pi/180
	v := [3]float64{math.Cos(d) * math.Cos(r), math.Cos(d) * math.Sin(r), math.Sin(d)}
	var g [3]float64
	for i := range 3 {
		g[i] = eqToGal[i][0]*v[0] + eqToGal[i][1]*v[1] + eqToGal[i][2]*v[2]
	}
	l = math.Atan2(g[1], g[0]) * 180 / math.Pi
	if l < 0 {
		l += 360
	}
	b = math.Asin(math.Max(-1, math.Min(1, g[2]))) * 180 / math.Pi
	return l, b
}
