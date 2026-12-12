package universe

import (
	"cmp"
	"slices"
	"strings"
)

// Categories, for the markers' colours.
const (
	CategoryGalaxy  = "galaxy"
	CategoryNebula  = "nebula"
	CategoryCluster = "cluster"
	CategoryStar    = "star"
	CategoryOther   = "other"
)

// Category is the colour category of a catalog kind ("" = other).
func Category(kind string) string {
	switch kind {
	case CategoryGalaxy, CategoryNebula, CategoryCluster, CategoryStar:
		return kind
	}
	return CategoryOther
}

// Picture is what Group needs to know of one finished picture.
type Picture struct {
	ID      string // the caller's id for it (its primary path)
	Object  string // FITS OBJECT / name-derived object, may be empty
	RA, Dec float64
	HasPos  bool
	Date    string // DATE-OBS, sorts newest first
}

// Target is one object of the user's: the pictures of it, where it is, and
// how far away.
type Target struct {
	// Key identifies the target: "cat:<catalog name>" for catalog objects,
	// else the normalised object name (NormalizeName), else "pic:<id>" for a
	// picture with no name at all. User distances are stored by it.
	Key      string
	Name     string
	Category string
	// RA/Dec J2000 and galactic L/B, degrees: the catalog position when the
	// object is in the catalog, else the newest picture's centre.
	RA, Dec, L, B float64
	DistanceLY    float64 // 0 = unknown
	DistSource    string  // SourceCatalog, SourceUser or ""
	// Names are the distinct object names of its pictures.
	Names []string
	// Pictures are the IDs of its pictures, newest first.
	Pictures []string
}

// Group makes one target per object from pictures. Pictures without a
// position whose object isn't in the catalog can't be placed and are left
// out. userDist maps a target Key to the user's distance (ly) for it, which
// wins over the catalog's.
func Group(pics []Picture, userDist map[string]float64) []Target {
	type acc struct {
		t     Target
		pics  []Picture
		match *Match
	}
	byKey := map[string]*acc{}
	var order []string
	for _, p := range pics {
		m, ok := Resolve(p.Object, p.RA, p.Dec, p.HasPos)
		var key string
		switch {
		case ok:
			key = "cat:" + m.Entry.Name
		case !p.HasPos:
			continue
		case NormalizeName(p.Object) != "":
			key = NormalizeName(p.Object)
		default:
			key = "pic:" + p.ID
		}
		a := byKey[key]
		if a == nil {
			a = &acc{t: Target{Key: key}}
			if ok {
				a.match = &m
			}
			byKey[key] = a
			order = append(order, key)
		}
		a.pics = append(a.pics, p)
	}

	out := make([]Target, 0, len(order))
	for _, key := range order {
		a := byKey[key]
		slices.SortStableFunc(a.pics, func(x, y Picture) int { return cmp.Compare(y.Date, x.Date) })
		t := a.t
		for _, p := range a.pics {
			t.Pictures = append(t.Pictures, p.ID)
			if n := strings.TrimSpace(p.Object); n != "" && !slices.Contains(t.Names, n) {
				t.Names = append(t.Names, n)
			}
		}
		if a.match != nil {
			e := a.match.Entry
			t.Name, t.Category = e.Name, Category(e.Kind)
			if e.Type == "star" {
				t.Category = CategoryStar
			}
			t.RA, t.Dec = e.RA, e.Dec
			if e.DistanceLY > 0 {
				t.DistanceLY, t.DistSource = e.DistanceLY, SourceCatalog
			}
		} else {
			newest := a.pics[0]
			t.Name, t.Category = strings.TrimSpace(newest.Object), CategoryOther
			t.RA, t.Dec = newest.RA, newest.Dec
		}
		if d, ok := userDist[key]; ok && d > 0 {
			t.DistanceLY, t.DistSource = d, SourceUser
		}
		t.L, t.B = Galactic(t.RA, t.Dec)
		out = append(out, t)
	}
	slices.SortFunc(out, func(x, y Target) int { return cmp.Compare(x.Key, y.Key) })
	return out
}

// Light is one light frame, for Integration.
type Light struct {
	Object  string
	ExpTime float64 // seconds
	Night   string  // observing night (stacking.NightOf)
}

// Effort is the time spent on one target.
type Effort struct {
	Hours  float64
	Nights int
}

// Integration totals the light frames per target Key, matching each frame's
// object name the way Group matches pictures' names (catalog, else the
// normalised name). Lights are matched by name only, not position.
func Integration(lights []Light) map[string]Effort {
	keyOf := map[string]string{} // object name → key
	nights := map[string]map[string]bool{}
	out := map[string]Effort{}
	for _, l := range lights {
		key, seen := keyOf[l.Object]
		if !seen {
			if m, ok := ResolveName(l.Object); ok {
				key = "cat:" + m.Entry.Name
			} else {
				key = NormalizeName(l.Object)
			}
			keyOf[l.Object] = key
		}
		if key == "" {
			continue
		}
		e := out[key]
		e.Hours += l.ExpTime / 3600
		if l.Night != "" {
			if nights[key] == nil {
				nights[key] = map[string]bool{}
			}
			nights[key][l.Night] = true
			e.Nights = len(nights[key])
		}
		out[key] = e
	}
	return out
}
