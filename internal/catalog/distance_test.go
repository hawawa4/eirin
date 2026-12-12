package catalog

import (
	"math"
	"testing"
)

func TestParseDistance(t *testing.T) {
	base := []string{"10.685", "41.269", "M31", "3.4", "dso"}
	tests := []struct {
		name string
		col  []string // the 6th column and after; nil = missing
		want float64
	}{
		{"missing", nil, 0},
		{"empty", []string{""}, 0},
		{"spaces", []string{"  "}, 0},
		{"garbage", []string{"far"}, 0},
		{"negative", []string{"-5"}, 0},
		{"infinite", []string{"Inf"}, 0},
		{"valid", []string{"2530000"}, 2530000},
		{"valid with spaces", []string{" 25.0 "}, 25},
		{"valid with kind after", []string{"444", "cluster"}, 444},
	}
	for _, tc := range tests {
		fields := append(append([]string{}, base...), tc.col...)
		if got := parseDistance(fields); got != tc.want {
			t.Errorf("%s: parseDistance(%q) = %v, want %v", tc.name, fields, got, tc.want)
		}
	}
}

func TestKnownDistances(t *testing.T) {
	tests := []struct {
		name string
		ly   float64
	}{
		{"M31", 2.5e6},
		{"NGC 224", 2.5e6},
		{"M45", 444},
		{"M13", 22000},
		{"M42", 1344},
		{"M87", 54e6},
		{"LMC", 160000},
		{"SMC", 200000},
		{"Vega", 25},
	}
	for _, tc := range tests {
		e, ok := LookupEntry(tc.name)
		if !ok {
			t.Errorf("%s not in the catalog", tc.name)
			continue
		}
		if math.Abs(e.DistanceLY-tc.ly) > 0.15*tc.ly {
			t.Errorf("%s (%s): distance %v ly, want %v ±15%%", tc.name, e.Name, e.DistanceLY, tc.ly)
		}
	}
}

func TestEveryEntryHasDistanceAndKind(t *testing.T) {
	valid := map[string]bool{"galaxy": true, "nebula": true, "cluster": true, "star": true, "other": true}
	for _, e := range AllEntries() {
		if e.DistanceLY <= 0 {
			t.Errorf("%s: no distance", e.Name)
		}
		if !valid[e.Kind] {
			t.Errorf("%s: invalid kind %q", e.Name, e.Kind)
		}
		if e.Type == "star" && e.Kind != "star" {
			t.Errorf("%s: star row with kind %q", e.Name, e.Kind)
		}
	}
}

func TestDuplicateObjectsAgree(t *testing.T) {
	// Rows naming the same object must give the same distance.
	pairs := [][2]string{
		{"M31 Andromeda Galaxy", "NGC 224 Andromeda Galaxy"},
		{"M81 Bode's Galaxy", "NGC 3031 M81 Bode"},
		{"M8 Lagoon Nebula", "NGC 6523 M8 Lagoon"},
		{"M104 Sombrero Galaxy", "NGC 4594 Sombrero"},
		{"M45 Pleiades", "NGC 1432/1435 Pleiades Neb."},
		{"M78", "NGC 2068 M78"},
	}
	for _, p := range pairs {
		a, okA := LookupEntry(p[0])
		b, okB := LookupEntry(p[1])
		if !okA || !okB {
			t.Errorf("missing %q or %q", p[0], p[1])
			continue
		}
		if a.DistanceLY != b.DistanceLY {
			t.Errorf("%q = %v ly but %q = %v ly", p[0], a.DistanceLY, p[1], b.DistanceLY)
		}
	}
}

func TestKinds(t *testing.T) {
	tests := map[string]string{
		"M31":                         "galaxy",
		"M42":                         "nebula",
		"M13":                         "cluster",
		"Vega":                        "star",
		"M45":                         "cluster",
		"NGC 1432/1435 Pleiades Neb.": "nebula",
		"NGC 2244":                    "cluster",
		"NGC 2237":                    "nebula",
		"M24":                         "cluster",
		"LMC":                         "galaxy",
	}
	for name, want := range tests {
		e, ok := LookupEntry(name)
		if !ok {
			t.Errorf("%s not in the catalog", name)
			continue
		}
		if e.Kind != want {
			t.Errorf("%s (%s): kind %q, want %q", name, e.Name, e.Kind, want)
		}
	}
}
