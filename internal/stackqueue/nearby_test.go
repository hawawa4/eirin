package stackqueue

import (
	"reflect"
	"testing"
	"time"
)

// at is a sub with a position and the field of a Seestar S50 (0.72°).
func at(path, dateObs, object, filter string, ra, dec float64) Sub {
	s := sub(path, dateObs, object, "Seestar S50", filter)
	s.RA, s.Dec, s.HasPos, s.FieldDeg = ra, dec, true, 0.72
	return s
}

func TestBuildMergesNamesAtTheSameSpot(t *testing.T) {
	subs := []Sub{
		// The Helix: "NGC 7293" one night, "C 63" on two others, slightly offset.
		at("/n1", "2026-11-28T21:00:00", "NGC 7293", "IRCUT", 337.41, -20.84),
		at("/c1", "2026-11-30T21:00:00", "C 63", "IRCUT", 337.44, -20.85),
		at("/c2", "2026-11-30T21:10:00", "C 63", "IRCUT", 337.44, -20.85),
		at("/c3", "2026-12-02T21:00:00", "C 63", "IRCUT", 337.43, -20.86),
		// Same spot, other filter: its own group (one night, so no entry).
		at("/l1", "2026-12-02T22:00:00", "NGC 7293", "LP", 337.41, -20.84),
		// A degree away: another target (one night, so no entry).
		at("/f1", "2026-12-02T22:00:00", "NGC 7184", "IRCUT", 338.0, -20.0),
	}
	got := Build(subs, nil, DefaultSettings(), now, time.UTC)
	if len(got) != 1 {
		t.Fatalf("want one merged entry, got %+v", got)
	}
	e := got[0]
	if e.Object != "C 63" || e.Key != (Group{"C 63", "S50", "IRCUT"}).Key() {
		t.Errorf("entry named %q (key %q), want the name with the most subs (C 63)", e.Object, e.Key)
	}
	if !reflect.DeepEqual(e.Also(), []string{"NGC 7293"}) {
		t.Errorf("Also = %v", e.Also())
	}
	if len(e.Members) != 2 || e.Members[0].Key != e.Key || e.Members[0].Subs != 3 || e.Members[1].Subs != 1 {
		t.Errorf("members = %+v", e.Members)
	}
	if len(e.Nights) != 3 || e.FirstNight() != "2026-11-28" || e.Subs != 4 {
		t.Errorf("nights %+v subs %d", e.Nights, e.Subs)
	}
	if !reflect.DeepEqual(e.Paths, []string{"/n1", "/c1", "/c2", "/c3"}) {
		t.Errorf("paths = %v", e.Paths)
	}

	// Kept apart on request: neither name has two nights on its own.
	s := DefaultSettings()
	s.SeparateNames = true
	if got := Build(subs, nil, s, now, time.UTC); len(got) != 1 || got[0].Object != "C 63" || len(got[0].Members) != 1 {
		t.Errorf("separate names: got %+v", got)
	}
}

func TestBuildNearbyScalesWithTheField(t *testing.T) {
	// Two names 0.4° apart: the same framing for a 2.2° field, not for a 0.72° one.
	subs := []Sub{
		at("/a", "2026-11-28T21:00:00", "M 42", "IRCUT", 83.82, -5.39),
		at("/b", "2026-11-30T21:00:00", "NGC 1976 721", "IRCUT", 83.82, -4.99),
	}
	if got := Build(subs, nil, DefaultSettings(), now, time.UTC); len(got) != 0 {
		t.Errorf("narrow field merged targets 0.4° apart: %+v", got)
	}
	for i := range subs {
		subs[i].FieldDeg = 2.2
	}
	if got := Build(subs, nil, DefaultSettings(), now, time.UTC); len(got) != 1 || len(got[0].Nights) != 2 {
		t.Errorf("wide field didn't merge: %+v", got)
	}
}

func TestBuildNearbyNeedsPositions(t *testing.T) {
	a := at("/a", "2026-11-28T21:00:00", "NGC 7293", "IRCUT", 337.41, -20.84)
	b := sub("/b", "2026-11-30T21:00:00", "C 63", "Seestar S50", "IRCUT")
	if got := Build([]Sub{a, b}, nil, DefaultSettings(), now, time.UTC); len(got) != 0 {
		t.Errorf("a name without a position was merged: %+v", got)
	}
}

func TestMergeNearbyAnchorsOnTheBiggestName(t *testing.T) {
	// A chain of framings 0.2° apart: each is near the next, but the last is
	// 0.4° from the anchor, beyond a third of a 0.72° field.
	subs := []Sub{
		at("/a1", "2026-11-28T21:00:00", "A", "IRCUT", 10.0, 0),
		at("/a2", "2026-11-28T21:10:00", "A", "IRCUT", 10.0, 0),
		at("/b1", "2026-11-29T21:00:00", "B", "IRCUT", 10.2, 0),
		at("/c1", "2026-11-30T21:00:00", "C", "IRCUT", 10.4, 0),
	}
	s := DefaultSettings()
	s.MinNights = 1
	got := Build(subs, nil, s, now, time.UTC)
	if len(got) != 2 {
		t.Fatalf("want A+B and C, got %+v", got)
	}
	byObject := map[string]Entry{}
	for _, e := range got {
		byObject[e.Object] = e
	}
	if e := byObject["A"]; !reflect.DeepEqual(e.Also(), []string{"B"}) {
		t.Errorf("A's entry also has %v, want [B]", e.Also())
	}
	if e, ok := byObject["C"]; !ok || len(e.Members) != 1 {
		t.Errorf("C should stand alone: %+v", got)
	}
}

func TestBuildDoneMarksPerName(t *testing.T) {
	// One name marked done: the other still counts, alone.
	subs := []Sub{
		at("/n1", "2026-11-28T21:00:00", "NGC 7293", "IRCUT", 337.41, -20.84),
		at("/n2", "2026-11-29T21:00:00", "NGC 7293", "IRCUT", 337.41, -20.84),
		at("/c1", "2026-11-30T21:00:00", "C 63", "IRCUT", 337.44, -20.85),
		at("/c2", "2026-12-02T21:00:00", "C 63", "IRCUT", 337.44, -20.85),
	}
	marks := map[string]Mark{
		(Group{"NGC 7293", "S50", "IRCUT"}).Key(): {DoneAt: now.AddDate(0, 0, -1), Until: now.AddDate(0, 0, 10)},
	}
	got := Build(subs, marks, DefaultSettings(), now, time.UTC)
	if len(got) != 1 || got[0].Object != "C 63" || len(got[0].Members) != 1 || got[0].Subs != 2 {
		t.Errorf("got %+v", got)
	}
}
