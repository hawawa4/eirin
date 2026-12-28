package stacking

import (
	"testing"
	"time"
)

func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	return loc
}

func TestNightOf(t *testing.T) {
	loc := berlin(t)
	cases := map[string]string{
		"2026-06-05T21:30:00.123456": "2026-06-05", // 23:30 local
		"2026-06-06T00:00:01.039090": "2026-06-05", // 02:00 local: same night
		"2026-06-06T09:59:00":        "2026-06-05", // 11:59 local, still the night before
		"2026-06-06T10:01:00":        "2026-06-06", // after local noon
		"2026-06-06T20:00:00Z":       "2026-06-06",
		"":                           NoNight,
		"garbage":                    NoNight,
	}
	for in, want := range cases {
		if got := NightOf(in, loc); got != want {
			t.Errorf("NightOf(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestSessionKey(t *testing.T) {
	loc := berlin(t)
	s := SessionOf("2026-06-06T00:00:01", "M 100", "S50_e4256f5d", "ircut", loc)
	if s.Telescope != "S50" || s.Filter != "IRCUT" || s.Night != "2026-06-05" {
		t.Errorf("session = %+v", s)
	}
	if got := s.Key(); got != "2026-06-05_M_100_S50_IRCUT" {
		t.Errorf("key = %s", got)
	}
	if got := (Session{Night: NoNight}).Key(); got != "no-date" {
		t.Errorf("empty key = %s", got)
	}
	if got := SessionOf("2026-06-06T00:00:01", "NGC 7293", "S50 Pro_8dc7900b", "LP", loc).Key(); got != "2026-06-05_NGC_7293_S50_Pro_LP" {
		t.Errorf("key = %s", got)
	}
}

func TestSafeName(t *testing.T) {
	cases := map[string]string{
		"M 100":        "M_100",
		" IC 434/x ":   "IC_434_x",
		"../etc":       "etc",
		"Sh2-155 (Ha)": "Sh2-155_Ha",
	}
	for in, want := range cases {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOutputStem(t *testing.T) {
	loc := berlin(t)
	info := StackInfo{Object: "M 100", Telescope: "S50_e4256f5d", Filter: "IRCUT", ExpTime: 20, DateObs: "2026-06-06T00:00:01", StackCount: 28}
	if got := OutputStem(info, "", "night", loc); got != "M_100_28x20s_2026-06-05_S50_IRCUT_night" {
		t.Errorf("got %s", got)
	}
	info2 := StackInfo{Object: "", Creator: "ZWO Seestar S50 Pro", ExpTime: 2.5, StackCount: 3}
	if got := OutputStem(info2, "2026-01-02", "stack", loc); got != "stack_3x2.5s_2026-01-02_S50Pro_stack" {
		t.Errorf("got %s", got)
	}
}
