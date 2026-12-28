package universe

import (
	"math"
	"strings"
	"sync"

	"github.com/hawawa4/eirin/internal/catalog"
)

// NearbyDeg is how far (degrees) a picture's centre may be from a catalog
// object for the picture to count as that object when its name isn't in the
// catalog.
const NearbyDeg = 0.5

// sameObjectDeg: catalog entries closer than this are one object listed
// twice ("M31 Andromeda Galaxy" and "NGC 224 Andromeda Galaxy").
const sameObjectDeg = 0.05

// Distance sources.
const (
	SourceCatalog = "catalog"
	SourceUser    = "user"
)

// Match is the catalog object behind a picture.
type Match struct {
	Entry catalog.Entry
	// ByName: matched by the picture's object name; else by position.
	ByName bool
}

// ResolveName finds the catalog object called name. Objects listed under
// several names resolve to the same (first listed) entry.
func ResolveName(name string) (Match, bool) {
	e, ok := catalog.LookupEntry(name)
	if !ok {
		return Match{}, false
	}
	return Match{Entry: canonical(e), ByName: true}, true
}

// ResolvePosition finds the catalog DSO nearest to (ra, dec), if it is
// within NearbyDeg.
func ResolvePosition(ra, dec float64) (Match, bool) {
	best, bestSep := catalog.Entry{}, math.Inf(1)
	for _, e := range catalog.AllEntries() {
		if e.Type != "dso" {
			continue
		}
		if s := separation(ra, dec, e.RA, e.Dec); s < bestSep {
			best, bestSep = e, s
		}
	}
	if bestSep > NearbyDeg {
		return Match{}, false
	}
	return Match{Entry: canonical(best)}, true
}

// Resolve finds the catalog object of a picture: by its object name, else by
// its position (hasPos: ra/dec are known).
func Resolve(object string, ra, dec float64, hasPos bool) (Match, bool) {
	if m, ok := ResolveName(object); ok {
		return m, true
	}
	if hasPos {
		return ResolvePosition(ra, dec)
	}
	return Match{}, false
}

var (
	canonOnce sync.Once
	canonMap  map[string]catalog.Entry
)

// canonical returns the first catalog entry of the same type at e's
// position, so duplicate listings of one object become one target.
func canonical(e catalog.Entry) catalog.Entry {
	canonOnce.Do(func() {
		all := catalog.AllEntries()
		canonMap = make(map[string]catalog.Entry, len(all))
		for i, x := range all {
			c := x
			for _, y := range all[:i] {
				if y.Type == x.Type && separation(x.RA, x.Dec, y.RA, y.Dec) < sameObjectDeg {
					c = y
					break
				}
			}
			if _, seen := canonMap[x.Name]; !seen {
				canonMap[x.Name] = c
			}
		}
	})
	if c, ok := canonMap[e.Name]; ok {
		return c
	}
	return e
}

// NormalizeName is the key of an object name the catalog doesn't know:
// lower case without spaces, underscores and hyphens ("NGC 7000" =
// "ngc_7000"). The store's pruning repeats this in SQL (store.normalizedObject).
func NormalizeName(name string) string {
	return strings.NewReplacer(" ", "", "_", "", "-", "").Replace(strings.ToLower(strings.TrimSpace(name)))
}

// separation is the angle between two RA/Dec positions, in degrees.
func separation(ra1, dec1, ra2, dec2 float64) float64 {
	r := math.Pi / 180
	c := math.Sin(dec1*r)*math.Sin(dec2*r) + math.Cos(dec1*r)*math.Cos(dec2*r)*math.Cos((ra1-ra2)*r)
	return math.Acos(math.Max(-1, math.Min(1, c))) / r
}
