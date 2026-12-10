// Package stackqueue finds what is worth a new project: objects captured on
// several recent nights with the same telescope and filter. It is pure logic
// over frame metadata; the Wails layer (internal/app/stackqueue.go) feeds it
// light frames from the library and the user's "done" marks.
package stackqueue

import (
	"sort"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/stacking"
)

// Defaults and limits of the queue settings.
const (
	DefaultWindowDays = 30
	DefaultMinNights  = 2
	DefaultDoneDays   = 30
	maxDays           = 3650
)

// Settings are the user's queue settings.
type Settings struct {
	// WindowDays: only nights from the last WindowDays days count.
	WindowDays int `json:"windowDays"`
	// MinNights: an entry needs subs from at least this many nights.
	MinNights int `json:"minNights"`
	// DoneDays: marking an entry done hides it for this many days.
	DoneDays int `json:"doneDays"`
	// Kind is the project kind the queue creates ("standard" or "nightly").
	Kind string `json:"kind"`
	// SeparateNames keeps every object name its own entry, even when several
	// names were shot at the same spot (by default they are one entry).
	SeparateNames bool `json:"separateNames"`
}

// DefaultSettings returns the out-of-the-box settings.
func DefaultSettings() Settings {
	return Settings{
		WindowDays: DefaultWindowDays,
		MinNights:  DefaultMinNights,
		DoneDays:   DefaultDoneDays,
		Kind:       "standard",
	}
}

// Normalize clamps out-of-range values back into range (zero means default).
func (s Settings) Normalize() Settings {
	d := DefaultSettings()
	if s.WindowDays <= 0 {
		s.WindowDays = d.WindowDays
	}
	if s.WindowDays > maxDays {
		s.WindowDays = maxDays
	}
	if s.MinNights <= 0 {
		s.MinNights = d.MinNights
	}
	if s.MinNights > s.WindowDays+1 {
		s.MinNights = s.WindowDays + 1
	}
	if s.DoneDays <= 0 {
		s.DoneDays = d.DoneDays
	}
	if s.DoneDays > maxDays {
		s.DoneDays = maxDays
	}
	if s.Kind != "standard" && s.Kind != "nightly" {
		s.Kind = d.Kind
	}
	return s
}

// Group is what one queue entry (and the project made from it) covers: one
// object with one telescope and one filter, as per-night sessions group them.
type Group struct {
	Object    string `json:"object"`
	Telescope string `json:"telescope"`
	Filter    string `json:"filter"`
}

// keySep separates the parts of a Key; it can't appear in header values.
const keySep = "\x1f"

// Key identifies the group (stable across runs; stored with done marks).
func (g Group) Key() string {
	return g.Object + keySep + g.Telescope + keySep + g.Filter
}

// ParseKey is the inverse of Key; ok is false if key isn't one.
func ParseKey(key string) (Group, bool) {
	parts := strings.Split(key, keySep)
	if len(parts) != 3 || parts[0] == "" {
		return Group{}, false
	}
	return Group{Object: parts[0], Telescope: parts[1], Filter: parts[2]}, true
}

// Label is the group for people: "M 42 S50 IRCUT".
func (g Group) Label() string {
	parts := []string{g.Object}
	for _, p := range []string{g.Telescope, g.Filter} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " ")
}

// Sub is a light frame of the library.
type Sub struct {
	Path      string
	DateObs   string
	Object    string
	Telescope string
	Filter    string
	ExpTime   float64
	// RA/Dec (degrees) of the frame centre, when HasPos.
	RA, Dec float64
	HasPos  bool
	// FieldDeg is the short side of its field in degrees (0 = unknown).
	FieldDeg float64
}

// Mark is the user's "done" mark on a group: the group is hidden until
// Until, and nights up to the one DoneAt fell in never count again.
type Mark struct {
	DoneAt time.Time
	Until  time.Time
}

// Night is one night of an entry.
type Night struct {
	Night    string  `json:"night"` // YYYY-MM-DD of the evening it started
	Subs     int     `json:"subs"`
	Exposure float64 `json:"exposure"` // seconds
}

// Member is one object name an entry gathers.
type Member struct {
	Group
	Key  string `json:"key"`
	Subs int    `json:"subs"`
}

// Entry is a queue entry: a group with subs from enough recent nights. When
// the target was captured under several names at the same spot (see
// mergeNearby), Group and Key are those of the name with the most subs and
// Members lists them all; otherwise Members is just the entry's own group.
// Done marks and projects are recorded per member.
type Entry struct {
	Group
	Key      string   `json:"key"`
	Members  []Member `json:"members"` // Group's first, then most subs first
	Nights   []Night `json:"nights"` // oldest first
	Subs     int     `json:"subs"`
	Exposure float64 `json:"exposure"`
	// Paths are the subs' library paths, in night order.
	Paths []string `json:"-"`
}

// Also are the entry's other object names, most subs first.
func (e Entry) Also() []string {
	out := []string{}
	for _, m := range e.Members {
		if m.Key != e.Key {
			out = append(out, m.Object)
		}
	}
	return out
}

// FirstNight and LastNight bound the entry's nights.
func (e Entry) FirstNight() string { return e.Nights[0].Night }
func (e Entry) LastNight() string  { return e.Nights[len(e.Nights)-1].Night }

// Build returns the queue: groups with subs from at least s.MinNights nights
// in the last s.WindowDays days, most recently captured first. Subs without
// an object or a usable DATE-OBS are ignored. A group marked done is left out
// until its mark expires, and then only its nights after the mark count.
// Unless s.SeparateNames, names of the same telescope and filter shot at the
// same spot are one entry (see mergeNearby), and their nights count together.
// Nights run noon to noon in loc (see stacking.NightOf).
func Build(subs []Sub, marks map[string]Mark, s Settings, now time.Time, loc *time.Location) []Entry {
	s = s.Normalize()
	if loc == nil {
		loc = time.Local
	}
	cutoff := WindowStart(s.WindowDays, now, loc)

	groups := map[string]*nameGroup{}
	var order []*nameGroup
	for _, sub := range subs {
		sess := stacking.SessionOf(sub.DateObs, sub.Object, sub.Telescope, sub.Filter, loc)
		if sess.Object == "" || sess.Night == stacking.NoNight || sess.Night < cutoff {
			continue
		}
		g := Group{Object: sess.Object, Telescope: sess.Telescope, Filter: sess.Filter}
		key := g.Key()
		if m, ok := marks[key]; ok {
			if now.Before(m.Until) {
				continue
			}
			if sess.Night <= NightOfTime(m.DoneAt, loc) {
				continue
			}
		}
		ng := groups[key]
		if ng == nil {
			ng = &nameGroup{group: g, key: key, nights: map[string]*Night{}, paths: map[string][]string{}}
			groups[key] = ng
			order = append(order, ng)
		}
		ng.add(sub, sess.Night)
	}

	var clusters [][]*nameGroup
	if s.SeparateNames {
		for _, g := range order {
			clusters = append(clusters, []*nameGroup{g})
		}
	} else {
		clusters = mergeNearby(order)
	}

	entries := []Entry{}
	for _, c := range clusters {
		e := entryOf(c)
		if len(e.Nights) < s.MinNights {
			continue
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.LastNight() != b.LastNight() {
			return a.LastNight() > b.LastNight()
		}
		if len(a.Nights) != len(b.Nights) {
			return len(a.Nights) > len(b.Nights)
		}
		return a.Key < b.Key
	})
	return entries
}

// WindowStart is the first night (YYYY-MM-DD) inside a window of days
// ending at now: the night of now minus days.
func WindowStart(days int, now time.Time, loc *time.Location) string {
	return NightOfTime(now.AddDate(0, 0, -days), loc)
}

// NightOfTime is the observing night t falls in (noon-to-noon in loc).
func NightOfTime(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	return t.In(loc).Add(-12 * time.Hour).Format("2006-01-02")
}

// SuggestedName is the default name of a project made from e, e.g.
// "M 42 S50 IRCUT 2026-11" (the month of its last night).
func SuggestedName(e Entry) string {
	name := e.Label()
	if len(e.Nights) > 0 && len(e.LastNight()) >= 7 {
		name += " " + e.LastNight()[:7]
	}
	return name
}
