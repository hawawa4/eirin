package catalog

import (
	"math"
	"time"
)

// j2000JD is the Julian date of the J2000.0 epoch.
const j2000JD = 2451545.0

// julianDate is t's Julian date (UTC is close enough to TT here: the minute
// between them moves a star by far less than an arcsecond).
func julianDate(t time.Time) float64 {
	return 2440587.5 + float64(t.UnixNano())/86400e9
}

// Precess moves equatorial coordinates (degrees) from the mean equator and
// equinox of from to those of to (IAU 1976 precession, Meeus' "Astronomical
// Algorithms" ch. 21). Proper motion and nutation are ignored: a few
// arcseconds over decades.
func Precess(ra, dec float64, from, to time.Time) (float64, float64) {
	T := (julianDate(from) - j2000JD) / 36525
	t := (julianDate(to) - julianDate(from)) / 36525
	arcsec := math.Pi / 180 / 3600
	zeta := ((2306.2181+1.39656*T-0.000139*T*T)*t + (0.30188-0.000344*T)*t*t + 0.017998*t*t*t) * arcsec
	z := ((2306.2181+1.39656*T-0.000139*T*T)*t + (1.09468+0.000066*T)*t*t + 0.018203*t*t*t) * arcsec
	theta := ((2004.3109-0.85330*T-0.000217*T*T)*t - (0.42665+0.000217*T)*t*t - 0.041833*t*t*t) * arcsec

	a0, d0 := ra*math.Pi/180, dec*math.Pi/180
	A := math.Cos(d0) * math.Sin(a0+zeta)
	B := math.Cos(theta)*math.Cos(d0)*math.Cos(a0+zeta) - math.Sin(theta)*math.Sin(d0)
	C := math.Sin(theta)*math.Cos(d0)*math.Cos(a0+zeta) + math.Cos(theta)*math.Sin(d0)
	a := math.Atan2(A, B) + z
	d := math.Asin(math.Max(-1, math.Min(1, C)))
	outRA := math.Mod(a*180/math.Pi+360, 360)
	return outRA, d * 180 / math.Pi
}

// J2000 is the J2000.0 epoch.
var J2000 = time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC)

// PrecessToJ2000 converts coordinates of the equinox of date at (JNow, as a
// Seestar writes them) to J2000, the frame of catalogs and plate solves.
func PrecessToJ2000(ra, dec float64, at time.Time) (float64, float64) {
	return Precess(ra, dec, at, J2000)
}
