package universe

import (
	"math"
	"slices"
	"testing"
)

func TestResolve(t *testing.T) {
	// By name, with the catalog's own spelling or another one.
	for _, name := range []string{"M31", "M 31", "m31"} {
		m, ok := Resolve(name, 0, 0, false)
		if !ok || m.Entry.Name != "M31 Andromeda Galaxy" || !m.ByName {
			t.Errorf("Resolve(%q) = %+v, %v", name, m, ok)
		}
	}
	// A duplicate listing resolves to the first one.
	if m, ok := Resolve("NGC 224", 0, 0, false); !ok || m.Entry.Name != "M31 Andromeda Galaxy" {
		t.Errorf("NGC 224 → %q, want M31's entry", m.Entry.Name)
	}
	// An unknown name near a catalog object resolves by position.
	m, ok := Resolve("My Andromeda", 10.70, 41.30, true)
	if !ok || m.Entry.Name != "M31 Andromeda Galaxy" || m.ByName {
		t.Errorf("by position: %+v, %v", m, ok)
	}
	// Too far from anything, or no position at all.
	if _, ok := Resolve("Nothing", 10, -80, true); ok {
		t.Error("an empty patch of sky should not resolve")
	}
	if _, ok := Resolve("Nothing", 0, 0, false); ok {
		t.Error("an unknown name without position should not resolve")
	}
}

func TestGroup(t *testing.T) {
	pics := []Picture{
		{ID: "a", Object: "M31", RA: 10.68, Dec: 41.27, HasPos: true, Date: "2026-10-01"},
		{ID: "b", Object: "NGC 224", RA: 10.70, Dec: 41.25, HasPos: true, Date: "2026-11-01"},
		{ID: "c", Object: "Comet thing", RA: 50, Dec: -70, HasPos: true, Date: "2026-01-01"},
		{ID: "d", Object: "comet_thing", RA: 51, Dec: -70, HasPos: true, Date: "2026-02-01"},
		{ID: "e", Object: "", RA: 120, Dec: -75, HasPos: true},
		{ID: "f", Object: "Unknown no pos"},          // left out: can't be placed
		{ID: "g", Object: "M13", Date: "2025-06-01"}, // placed by the catalog
	}
	got := Group(pics, map[string]float64{"cometthing": 1234})
	keys := make([]string, len(got))
	for i, tg := range got {
		keys[i] = tg.Key
	}
	want := []string{"cat:M13 Hercules Cluster", "cat:M31 Andromeda Galaxy", "cometthing", "pic:e"}
	if !slices.Equal(keys, want) {
		t.Fatalf("keys = %v, want %v", keys, want)
	}

	m31 := got[1]
	if !slices.Equal(m31.Pictures, []string{"b", "a"}) {
		t.Errorf("M31 pictures = %v, want newest first", m31.Pictures)
	}
	if !slices.Equal(m31.Names, []string{"NGC 224", "M31"}) {
		t.Errorf("M31 names = %v", m31.Names)
	}
	if math.Abs(m31.L-121.17) > 0.05 || math.Abs(m31.B+21.57) > 0.05 {
		t.Errorf("M31 at l=%.2f b=%.2f", m31.L, m31.B)
	}

	comet := got[2]
	if comet.Name != "comet_thing" || comet.RA != 51 || comet.Category != CategoryOther {
		t.Errorf("comet: %+v", comet)
	}
	if comet.DistanceLY != 1234 || comet.DistSource != SourceUser {
		t.Errorf("comet distance = %v (%s), want the user's", comet.DistanceLY, comet.DistSource)
	}
	if got[3].DistanceLY != 0 || got[3].DistSource != "" {
		t.Errorf("unnamed picture has a distance: %+v", got[3])
	}
}

func TestCategory(t *testing.T) {
	for kind, want := range map[string]string{
		"galaxy": CategoryGalaxy, "nebula": CategoryNebula, "cluster": CategoryCluster,
		"star": CategoryStar, "": CategoryOther, "quasar": CategoryOther,
	} {
		if got := Category(kind); got != want {
			t.Errorf("Category(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestIntegration(t *testing.T) {
	got := Integration([]Light{
		{Object: "M 31", ExpTime: 1800, Night: "2026-10-01"},
		{Object: "M31", ExpTime: 1800, Night: "2026-10-01"},
		{Object: "NGC 224", ExpTime: 3600, Night: "2026-10-02"},
		{Object: "Comet Thing", ExpTime: 900, Night: ""},
		{Object: "", ExpTime: 900, Night: "2026-10-02"},
	})
	if e := got["cat:M31 Andromeda Galaxy"]; e.Hours != 2 || e.Nights != 2 {
		t.Errorf("M31 = %+v, want 2 h over 2 nights", e)
	}
	if e := got["cometthing"]; e.Hours != 0.25 || e.Nights != 0 {
		t.Errorf("comet = %+v", e)
	}
	if len(got) != 2 {
		t.Errorf("got %d keys, want 2 (unnamed lights are skipped)", len(got))
	}
}
