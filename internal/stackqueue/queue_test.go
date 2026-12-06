package stackqueue

import (
	"testing"
	"time"
)

// now is 2026-12-06 15:00 UTC; tests use UTC as the local zone.
var now = time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)

func sub(path, dateObs, object, scope, filter string) Sub {
	return Sub{Path: path, DateObs: dateObs, Object: object, Telescope: scope, Filter: filter, ExpTime: 10}
}

func TestBuildGroupsByObjectScopeFilter(t *testing.T) {
	subs := []Sub{
		// M 42 S50 IRCUT: two nights (the second crosses midnight: still one night)
		sub("/a1", "2026-12-01T21:00:00", "M 42", "Seestar S50", "IRCUT"),
		sub("/a2", "2026-12-02T01:00:00", "M 42", "Seestar S50", "IRCUT"),
		sub("/a3", "2026-12-03T22:00:00", "M 42", "Seestar S50", "IRCUT"),
		// M 42 S50 LP: one night only
		sub("/b1", "2026-12-03T22:00:00", "M 42", "Seestar S50", "LP"),
		// M 31 S30 IRCUT: three nights
		sub("/c1", "2026-11-20T20:00:00", "M 31", "Seestar S30", "ircut"),
		sub("/c2", "2026-11-21T20:00:00", "M 31", "Seestar S30", "IRCUT"),
		sub("/c3", "2026-11-25T20:00:00", "M 31", "Seestar S30", "IRCUT"),
		// ignored: no object, no date
		sub("/x1", "2026-12-01T21:00:00", "", "Seestar S50", "IRCUT"),
		sub("/x2", "", "M 1", "Seestar S50", "IRCUT"),
	}
	got := Build(subs, nil, DefaultSettings(), now, time.UTC)
	if len(got) != 2 {
		t.Fatalf("want 2 entries, got %d: %+v", len(got), got)
	}
	m42 := got[0]
	if m42.Label() != "M 42 S50 IRCUT" {
		t.Errorf("first entry = %q, want the most recent (M 42 S50 IRCUT)", m42.Label())
	}
	if len(m42.Nights) != 2 || m42.Nights[0].Night != "2026-12-01" || m42.Nights[0].Subs != 2 || m42.Nights[1].Night != "2026-12-03" {
		t.Errorf("M 42 nights = %+v", m42.Nights)
	}
	if m42.Subs != 3 || m42.Exposure != 30 || len(m42.Paths) != 3 {
		t.Errorf("M 42 totals: subs %d exposure %v paths %v", m42.Subs, m42.Exposure, m42.Paths)
	}
	m31 := got[1]
	if m31.Label() != "M 31 S30 IRCUT" || len(m31.Nights) != 3 {
		t.Errorf("second entry = %q with %d nights", m31.Label(), len(m31.Nights))
	}
	if ParseKeyMust(t, m31.Key) != m31.Group {
		t.Errorf("key round trip failed for %q", m31.Key)
	}
}

func ParseKeyMust(t *testing.T, key string) Group {
	t.Helper()
	g, ok := ParseKey(key)
	if !ok {
		t.Fatalf("ParseKey(%q) failed", key)
	}
	return g
}

func TestBuildWindowAndMinNights(t *testing.T) {
	subs := []Sub{
		sub("/old", "2026-10-01T21:00:00", "M 33", "S50", "IRCUT"),
		sub("/new", "2026-12-01T21:00:00", "M 33", "S50", "IRCUT"),
	}
	if got := Build(subs, nil, DefaultSettings(), now, time.UTC); len(got) != 0 {
		t.Errorf("night outside the 30-day window counted: %+v", got)
	}
	s := DefaultSettings()
	s.WindowDays = 90
	if got := Build(subs, nil, s, now, time.UTC); len(got) != 1 {
		t.Errorf("90-day window: want 1 entry, got %d", len(got))
	}
	s = DefaultSettings()
	s.MinNights = 1
	if got := Build(subs, nil, s, now, time.UTC); len(got) != 1 || len(got[0].Nights) != 1 {
		t.Errorf("min 1 night: got %+v", got)
	}
}

func TestBuildDoneMarks(t *testing.T) {
	g := Group{Object: "M 42", Telescope: "S50", Filter: "IRCUT"}
	subs := []Sub{
		sub("/1", "2026-11-28T21:00:00", "M 42", "S50", "IRCUT"),
		sub("/2", "2026-11-29T21:00:00", "M 42", "S50", "IRCUT"),
		sub("/3", "2026-12-04T21:00:00", "M 42", "S50", "IRCUT"),
		sub("/4", "2026-12-05T21:00:00", "M 42", "S50", "IRCUT"),
	}
	s := DefaultSettings()
	s.WindowDays = 60

	// Marked done on the morning of Dec 1st, hidden until Dec 10th.
	doneAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	marks := map[string]Mark{g.Key(): {DoneAt: doneAt, Until: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)}}
	if got := Build(subs, marks, s, now, time.UTC); len(got) != 0 {
		t.Errorf("hidden entry shown: %+v", got)
	}

	// After the mark expires, only the nights after it count.
	later := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	got := Build(subs, marks, s, later, time.UTC)
	if len(got) != 1 || len(got[0].Nights) != 2 || got[0].FirstNight() != "2026-12-04" {
		t.Fatalf("after expiry: got %+v", got)
	}

	// A night marked done while it was going on (before noon next day) is done too.
	marks[g.Key()] = Mark{DoneAt: time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC), Until: doneAt}
	if got := Build(subs, marks, s, later, time.UTC); len(got) != 0 {
		t.Errorf("only one night after the mark, still shown: %+v", got)
	}
}

func TestNormalize(t *testing.T) {
	s := Settings{WindowDays: -1, MinNights: 0, DoneDays: 99999, Kind: "bogus"}.Normalize()
	if s.WindowDays != DefaultWindowDays || s.MinNights != DefaultMinNights || s.DoneDays != maxDays || s.Kind != "standard" {
		t.Errorf("Normalize = %+v", s)
	}
	if s := (Settings{WindowDays: 3, MinNights: 10}).Normalize(); s.MinNights != 4 {
		t.Errorf("MinNights not clamped to the window: %+v", s)
	}
}

func TestSuggestedName(t *testing.T) {
	e := Entry{Group: Group{Object: "M 42", Telescope: "S50", Filter: "IRCUT"}, Nights: []Night{{Night: "2026-11-30"}, {Night: "2026-12-02"}}}
	if got := SuggestedName(e); got != "M 42 S50 IRCUT 2026-12" {
		t.Errorf("SuggestedName = %q", got)
	}
	e.Telescope, e.Filter = "", ""
	if got := SuggestedName(e); got != "M 42 2026-12" {
		t.Errorf("SuggestedName without scope/filter = %q", got)
	}
}
