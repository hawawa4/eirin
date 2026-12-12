package universe

import (
	"math"
	"testing"
)

func TestGalactic(t *testing.T) {
	tests := []struct {
		name    string
		ra, dec float64
		l, b    float64
	}{
		// Sgr A* (the Galactic Center).
		{"Galactic Center", 266.41683, -29.00781, 359.944, -0.046},
		// The north galactic pole is RA 192.85948°, Dec +27.12825° (J2000).
		{"north galactic pole", 192.85948, 27.12825, 0, 90},
		// M31.
		{"M31", 10.68471, 41.26875, 121.174, -21.573},
		// Vega.
		{"Vega", 279.23473, 38.78369, 67.448, 19.237},
	}
	for _, tt := range tests {
		l, b := Galactic(tt.ra, tt.dec)
		if math.Abs(b-tt.b) > 0.01 {
			t.Errorf("%s: b = %.3f, want %.3f", tt.name, b, tt.b)
		}
		if math.Abs(tt.b) < 89.9 && angleDiff(l, tt.l) > 0.01 {
			t.Errorf("%s: l = %.3f, want %.3f", tt.name, l, tt.l)
		}
	}
}

func angleDiff(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360)
	return math.Min(d, 360-d)
}
