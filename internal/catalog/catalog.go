package catalog

import (
	_ "embed"
	"math"
	"strconv"
	"strings"
	"sync"
)

// Annotation is a labeled point projected onto the image plane.
type Annotation struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Label string  `json:"label"`
	Type  string  `json:"type"` // "star" or "dso"
	Mag   float64 `json:"mag"`
}

//go:embed data/catalog.tsv
var catalogTSV string

type catalogEntry struct {
	RA, Dec    float64
	Name       string
	Mag        float64
	Type       string
	DistanceLY float64
	Kind       string
}

// Entry is a catalog object exposed to callers outside this package.
// DistanceLY is the distance from the Sun in light years, 0 when unknown.
// Kind is what the object is: galaxy, nebula, cluster, star or other ("" in
// rows that don't say).
type Entry struct {
	RA, Dec    float64
	Name       string
	Mag        float64
	Type       string
	DistanceLY float64
	Kind       string
}

// AllEntries returns all catalog objects.
func AllEntries() []Entry {
	raw := loadCatalog()
	out := make([]Entry, len(raw))
	for i, e := range raw {
		out[i] = Entry(e)
	}
	return out
}

// LookupByName returns the RA/Dec (decimal degrees) for a catalog object
// matching the query (case-insensitive). Tries exact match first, then with
// spaces/underscores/hyphens removed, then against the designation that leads
// the catalog name ("M 31" finds "M31 Andromeda Galaxy"). Returns (0,0,false)
// if not found.
func LookupByName(query string) (ra, dec float64, ok bool) {
	e, ok := LookupEntry(query)
	return e.RA, e.Dec, ok
}

// LookupEntry is LookupByName returning the whole catalog entry.
func LookupEntry(query string) (Entry, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return Entry{}, false
	}
	entries := loadCatalog()

	// 1. Exact match (case-insensitive)
	for _, e := range entries {
		if strings.ToLower(e.Name) == q {
			return Entry(e), true
		}
	}

	// 2. Normalized match — strip spaces, underscores, hyphens from both sides
	normalize := func(s string) string {
		r := strings.NewReplacer(" ", "", "_", "", "-", "")
		return r.Replace(strings.ToLower(s))
	}
	qn := normalize(q)
	for _, e := range entries {
		if normalize(e.Name) == qn {
			return Entry(e), true
		}
	}

	// 3. Designation match — catalog names lead with the designation and add a
	// common name ("M31 Andromeda Galaxy", "IC 434 Horsehead Region"), so
	// compare the query with the name's first one or two words.
	for _, e := range entries {
		words := strings.Fields(e.Name)
		for n := 1; n <= 2 && n <= len(words); n++ {
			if normalize(strings.Join(words[:n], "")) == qn {
				return Entry(e), true
			}
		}
	}

	return Entry{}, false
}

var (
	catalogOnce    sync.Once
	catalogEntries []catalogEntry
)

func loadCatalog() []catalogEntry {
	catalogOnce.Do(func() {
		lines := strings.Split(catalogTSV, "\n")
		entries := make([]catalogEntry, 0, len(lines))
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Split(line, "\t")
			if len(fields) < 5 {
				continue
			}
			ra, err1 := strconv.ParseFloat(strings.TrimSpace(fields[0]), 64)
			dec, err2 := strconv.ParseFloat(strings.TrimSpace(fields[1]), 64)
			if err1 != nil || err2 != nil {
				continue
			}
			mag, _ := strconv.ParseFloat(strings.TrimSpace(fields[3]), 64)
			entries = append(entries, catalogEntry{
				RA:         ra,
				Dec:        dec,
				Name:       strings.TrimSpace(fields[2]),
				Mag:        mag,
				Type:       strings.TrimSpace(fields[4]),
				DistanceLY: parseDistance(fields),
				Kind:       column(fields, 6),
			})
		}
		catalogEntries = entries
	})
	return catalogEntries
}

// column returns the trimmed n-th (0-based) field, "" when missing.
func column(fields []string, n int) string {
	if n >= len(fields) {
		return ""
	}
	return strings.TrimSpace(fields[n])
}

// parseDistance reads the optional 6th column (distance in light years);
// empty, missing or invalid means unknown (0).
func parseDistance(fields []string) float64 {
	if len(fields) < 6 {
		return 0
	}
	d, err := strconv.ParseFloat(strings.TrimSpace(fields[5]), 64)
	if err != nil || d <= 0 || math.IsInf(d, 0) {
		return 0
	}
	return d
}

// GetAnnotations returns catalog objects visible within the frame defined by the
// plate-solve result (raCenter/decCenter in degrees, pixelScale in arcsec/pixel,
// rotation in degrees CCW from North, image dimensions in pixels).
func GetAnnotations(raCenter, decCenter, pixelScale, rotation float64, width, height int) []Annotation {
	if pixelScale <= 0 || width <= 0 || height <= 0 {
		return nil
	}

	entries := loadCatalog()

	ra0 := deg2rad(raCenter)
	dec0 := deg2rad(decCenter)
	rotRad := deg2rad(rotation)
	scaleDeg := deg2rad(pixelScale / 3600.0) // arcsec/px → deg/px → rad/px

	cx := float64(width) / 2
	cy := float64(height) / 2

	// Deduplicate by label to avoid showing the same object twice from the catalog
	seen := make(map[string]bool)
	var out []Annotation

	for _, s := range entries {
		if seen[s.Name] {
			continue
		}
		ra := deg2rad(s.RA)
		dec := deg2rad(s.Dec)

		// Gnomonic (tangential) projection
		dRA := ra - ra0
		denom := math.Sin(dec0)*math.Sin(dec) + math.Cos(dec0)*math.Cos(dec)*math.Cos(dRA)
		if denom <= 0 {
			continue
		}
		xi := math.Cos(dec) * math.Sin(dRA) / denom
		eta := (math.Cos(dec0)*math.Sin(dec) - math.Sin(dec0)*math.Cos(dec)*math.Cos(dRA)) / denom

		xPx := xi / scaleDeg
		yPx := -eta / scaleDeg // flip: eta north = y up

		// Apply field rotation
		cosR := math.Cos(rotRad)
		sinR := math.Sin(rotRad)
		xRot := xPx*cosR - yPx*sinR
		yRot := xPx*sinR + yPx*cosR

		px := cx + xRot
		py := cy + yRot

		margin := 20.0
		if px < -margin || px > float64(width)+margin || py < -margin || py > float64(height)+margin {
			continue
		}

		seen[s.Name] = true
		out = append(out, Annotation{
			X:     math.Round(px*10) / 10,
			Y:     math.Round(py*10) / 10,
			Label: s.Name,
			Type:  s.Type,
			Mag:   s.Mag,
		})
	}
	return out
}
