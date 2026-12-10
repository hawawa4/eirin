package catalog

import (
	"math"
	"testing"
	"time"
)

func TestPrecessMeeusExample(t *testing.T) {
	// Meeus, "Astronomical Algorithms", example 21.b: θ Persei (J2000, proper
	// motion already applied) to 2028 Nov 13.19 TD.
	to := time.Date(2028, 11, 13, 4, 33, 36, 0, time.UTC)
	ra, dec := Precess(41.054063, 49.227750, J2000, to)
	if math.Abs(ra-41.547214) > 1e-4 || math.Abs(dec-49.348483) > 1e-4 {
		t.Errorf("Precess = %.6f, %.6f; want 41.547214, 49.348483", ra, dec)
	}
}

func TestPrecessToJ2000RoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 9, 2, 28, 12, 0, time.UTC)
	for _, c := range [][2]float64{{84.058, -5.138}, {337.44, -20.85}, {0.1, 89.2}, {359.9, -60}} {
		ra, dec := Precess(c[0], c[1], J2000, at)
		back, backDec := PrecessToJ2000(ra, dec, at)
		dra := math.Abs(math.Mod(back-c[0]+540, 360) - 180)
		if dra*math.Cos(c[1]*math.Pi/180) > 1e-6 || math.Abs(backDec-c[1]) > 1e-6 {
			t.Errorf("%v: round trip gave %.7f, %.7f", c, back, backDec)
		}
		// 26 years of precession moves a star by a fraction of a degree.
		moved := (math.Mod(ra-c[0]+540, 360) - 180) * math.Cos(c[1]*math.Pi/180)
		if d := math.Hypot(moved, dec-c[1]); c[1] < 80 && (d < 0.15 || d > 0.45) {
			t.Errorf("%v: moved %.3f°, want 0.15–0.45°", c, d)
		}
	}
}
