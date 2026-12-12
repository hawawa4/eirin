package stacking

import (
	"math"
	"testing"
)

func TestDetectMosaic(t *testing.T) {
	field := 0.73 // S50: about 0.73° × 1.29°
	// One target with dithering and drift: not a mosaic.
	var single []Pointing
	for i := 0; i < 200; i++ {
		single = append(single, Pointing{RA: 83.82 + 0.03*math.Sin(float64(i)), Dec: -5.39 + 0.02*math.Cos(float64(i)*1.3)})
	}
	if s := DetectMosaic(single, field); s.Mosaic || s.SpreadDeg > 0.05 {
		t.Errorf("single target = %+v", s)
	}
	// A few stray frames don't make a mosaic.
	stray := append(append([]Pointing{}, single...), Pointing{RA: 85, Dec: -4}, Pointing{RA: 82, Dec: -6})
	if s := DetectMosaic(stray, field); s.Mosaic {
		t.Errorf("strays = %+v", s)
	}
	// A 2×2 mosaic with panels 0.6° apart.
	var mosaic []Pointing
	for _, p := range []Pointing{{83.5, -5.1}, {84.1, -5.1}, {83.5, -5.7}, {84.1, -5.7}} {
		for i := 0; i < 50; i++ {
			mosaic = append(mosaic, Pointing{RA: p.RA + 0.005*float64(i%3), Dec: p.Dec})
		}
	}
	if s := DetectMosaic(mosaic, field); !s.Mosaic || s.Pointings != 200 {
		t.Errorf("mosaic = %+v", s)
	}
	// Two panels side by side, overlapping by 20%: centres 0.8 field apart.
	var pair []Pointing
	for i := 0; i < 40; i++ {
		pair = append(pair, Pointing{RA: 83.5 + 0.8*field*float64(i%2), Dec: -5.4})
	}
	if s := DetectMosaic(pair, field); !s.Mosaic {
		t.Errorf("two panels = %+v", s)
	}
	// Across RA 0h.
	wrap := []Pointing{{359.9, 10}, {0.1, 10}, {359.95, 10.02}, {0.05, 9.98}}
	if s := DetectMosaic(wrap, field); s.Mosaic || s.SpreadDeg > 0.2 {
		t.Errorf("RA wrap = %+v", s)
	}
	// Too few positions or no field: never a mosaic.
	if DetectMosaic(mosaic[:3], field).Mosaic || DetectMosaic(mosaic, 0).Mosaic {
		t.Error("undecidable case reported a mosaic")
	}
}
