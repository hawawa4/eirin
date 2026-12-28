package mcpserver

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/coverage"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
	"github.com/hawawa4/eirin/internal/universe"
)

// Values of FrameFilter.Rejected.
const (
	RejectedExclude = "exclude"
	RejectedOnly    = "only"
	RejectedInclude = "include"
)

// FrameFilter chooses frames of the library. Empty fields don't filter.
type FrameFilter struct {
	Types     []string `json:"types,omitempty" jsonschema:"frame types: light, dark, flat, bias, stacked, processed (finished FITS), image (PNG/JPEG/TIFF)"`
	Object    string   `json:"object,omitempty" jsonschema:"object name; case, spaces, hyphens and underscores don't matter (M31 = m 31)"`
	Telescope string   `json:"telescope,omitempty" jsonschema:"part of the telescope's name"`
	Filter    string   `json:"filter,omitempty" jsonschema:"optical filter, e.g. IRCUT or LP"`
	From      string   `json:"from,omitempty" jsonschema:"first night, YYYY-MM-DD (a night runs noon to noon, local time)"`
	To        string   `json:"to,omitempty" jsonschema:"last night, YYYY-MM-DD, included"`
	Folder    string   `json:"folder,omitempty" jsonschema:"folder it is in, at any depth: absolute, or relative to the library root"`
	Name      string   `json:"name,omitempty" jsonschema:"part of the file name"`
	Rejected  string   `json:"rejected,omitempty" jsonschema:"exclude (default), only or include rejected frames"`
	Public    *bool    `json:"public,omitempty" jsonschema:"only pictures that are (true) or aren't (false) in the public gallery"`
	// RA, Dec and Radius choose the frames pointing near a spot (J2000).
	RA        *float64 `json:"raDeg,omitempty" jsonschema:"with decDeg and radiusDeg: only frames whose centre is this close to a position (J2000, degrees), e.g. one panel of a mosaic"`
	Dec       *float64 `json:"decDeg,omitempty"`
	Radius    float64  `json:"radiusDeg,omitempty"`
	MinSizeMB float64  `json:"minSizeMB,omitempty" jsonschema:"only files at least this big"`
}

func dateOnly(s string) error {
	if s == "" {
		return nil
	}
	if _, err := time.Parse(time.DateOnly, s); err != nil {
		return fmt.Errorf("%q is not a YYYY-MM-DD date", s)
	}
	return nil
}

// Apply returns the frames f chooses. root is the library root and loc the
// time zone nights are counted in.
func (f FrameFilter) Apply(frames []store.Frame, root string, loc *time.Location) ([]store.Frame, error) {
	if err := dateOnly(f.From); err != nil {
		return nil, err
	}
	if err := dateOnly(f.To); err != nil {
		return nil, err
	}
	switch f.Rejected {
	case "", RejectedExclude, RejectedOnly, RejectedInclude:
	default:
		return nil, fmt.Errorf("rejected must be exclude, only or include, not %q", f.Rejected)
	}
	if (f.RA == nil) != (f.Dec == nil) || (f.RA == nil) != (f.Radius <= 0) {
		return nil, errors.New("a position needs raDeg, decDeg and radiusDeg together")
	}
	types := map[string]bool{}
	for _, t := range f.Types {
		switch t {
		case store.FrameTypeLight, store.FrameTypeDark, store.FrameTypeFlat, store.FrameTypeBias,
			store.FrameTypeStacked, store.FrameTypeProcessed, store.FrameTypeImage:
			types[t] = true
		default:
			return nil, fmt.Errorf("unknown frame type %q", t)
		}
	}
	folder := f.Folder
	if folder != "" {
		if !filepath.IsAbs(folder) {
			folder = filepath.Join(root, folder)
		}
		folder = strings.TrimSuffix(filepath.Clean(folder), string(filepath.Separator)) + string(filepath.Separator)
	}
	object := universe.NormalizeName(f.Object)
	telescope, filter, name := strings.ToLower(f.Telescope), strings.ToLower(f.Filter), strings.ToLower(f.Name)

	out := []store.Frame{}
	for _, fr := range frames {
		switch {
		case len(types) > 0 && !types[fr.FrameType],
			object != "" && universe.NormalizeName(fr.Object) != object,
			telescope != "" && !strings.Contains(strings.ToLower(fr.Telescope), telescope),
			filter != "" && strings.ToLower(fr.Filter) != filter,
			folder != "" && !strings.HasPrefix(fr.NasPath, folder),
			name != "" && !strings.Contains(strings.ToLower(filepath.Base(fr.NasPath)), name),
			fr.Rejected && (f.Rejected == "" || f.Rejected == RejectedExclude),
			!fr.Rejected && f.Rejected == RejectedOnly,
			f.Public != nil && fr.Public != *f.Public,
			f.RA != nil && !near(fr, *f.RA, *f.Dec, f.Radius),
			f.MinSizeMB > 0 && float64(fr.FileSize) < f.MinSizeMB*1e6:
			continue
		}
		if f.From != "" || f.To != "" {
			// A frame without a date is in no range.
			n := night(fr, loc)
			if n == "" || (f.From != "" && n < f.From) || (f.To != "" && n > f.To) {
				continue
			}
		}
		out = append(out, fr)
	}
	return out, nil
}

// near reports whether the frame's centre is known and within radius degrees
// of ra, dec.
func near(f store.Frame, ra, dec, radius float64) bool {
	return f.RA != nil && f.Dec != nil && (*f.RA != 0 || *f.Dec != 0) && coverage.Separation(*f.RA, *f.Dec, ra, dec) <= radius
}

// night is the frame's observing night (YYYY-MM-DD), "" when it has no date.
func night(f store.Frame, loc *time.Location) string {
	if _, ok := stacking.ParseDateObs(f.DateObs); !ok {
		return ""
	}
	return stacking.NightOf(f.DateObs, loc)
}

// FrameInfo is a frame as agents see it.
type FrameInfo struct {
	Path      string  `json:"path"`
	Type      string  `json:"type"`
	Object    string  `json:"object,omitempty"`
	Telescope string  `json:"telescope,omitempty"`
	Filter    string  `json:"filter,omitempty"`
	Date      string  `json:"date,omitempty"` // UTC
	Exposure  float64 `json:"exposureSeconds,omitempty"`
	SizeMB    float64 `json:"sizeMB"`
	Rejected  bool    `json:"rejected,omitempty"`
	Public    bool    `json:"public,omitempty"`
	RA        float64 `json:"raDeg,omitempty"` // of its centre, J2000
	Dec       float64 `json:"decDeg,omitempty"`
	FWHM      float64 `json:"fwhm,omitempty"`
	FWHMUnit  string  `json:"fwhmUnit,omitempty"`
	Stars     int64   `json:"stars,omitempty"`
	Unusable  string  `json:"analysisError,omitempty"`
}

// Info returns f as agents see it.
func Info(f store.Frame) FrameInfo {
	i := FrameInfo{
		Path: f.NasPath, Type: f.FrameType, Object: f.Object, Telescope: f.Telescope, Filter: f.Filter,
		Date: f.DateObs, Exposure: f.ExpTime, SizeMB: round(float64(f.FileSize)/1e6, 1),
		Rejected: f.Rejected, Public: f.Public, Unusable: f.AnalysisError,
	}
	if f.RA != nil && f.Dec != nil {
		i.RA, i.Dec = round(*f.RA, 4), round(*f.Dec, 4)
	}
	if f.FWHM != nil && *f.FWHM > 0 {
		i.FWHM, i.FWHMUnit = round(*f.FWHM, 2), f.FWHMUnit
	}
	if f.StarCount != nil {
		i.Stars = *f.StarCount
	}
	return i
}

func round(v float64, digits int) float64 {
	p := math.Pow10(digits)
	return math.Round(v*p) / p
}

// Sort orders frames by "date" (newest first, the default), "oldest", "size"
// (biggest first) or "name".
func Sort(frames []store.Frame, by string) error {
	var less func(a, b store.Frame) bool
	switch by {
	case "", "date":
		less = func(a, b store.Frame) bool { return a.DateObs > b.DateObs }
	case "oldest":
		less = func(a, b store.Frame) bool { return a.DateObs < b.DateObs }
	case "size":
		less = func(a, b store.Frame) bool { return a.FileSize > b.FileSize }
	case "name":
		less = func(a, b store.Frame) bool { return a.NasPath < b.NasPath }
	default:
		return fmt.Errorf("unknown sort %q: use date, oldest, size or name", by)
	}
	sort.SliceStable(frames, func(i, j int) bool { return less(frames[i], frames[j]) })
	return nil
}

// Totals sums up frames.
type Totals struct {
	Frames int     `json:"frames"`
	SizeGB float64 `json:"sizeGB"`
	// NoSize counts the frames whose size isn't known (0 in SizeGB).
	NoSize int `json:"framesWithoutSize,omitempty"`
	// Hours is the exposure of the light frames.
	Hours      float64 `json:"lightHours,omitempty"`
	Nights     int     `json:"nights,omitempty"`
	FirstNight string  `json:"firstNight,omitempty"`
	LastNight  string  `json:"lastNight,omitempty"`
}

// Group is one line of a summary.
type Group struct {
	By map[string]string `json:"by"`
	Totals
}

type sums struct {
	frames  int
	bytes   int64
	noSize  int
	seconds float64
	nights  map[string]bool
}

func (s *sums) add(f store.Frame, loc *time.Location) {
	s.frames++
	s.bytes += f.FileSize
	if f.FileSize == 0 {
		s.noSize++
	}
	if f.FrameType == store.FrameTypeLight {
		s.seconds += f.ExpTime
	}
	if n := night(f, loc); n != "" {
		if s.nights == nil {
			s.nights = map[string]bool{}
		}
		s.nights[n] = true
	}
}

func (s *sums) totals() Totals {
	t := Totals{Frames: s.frames, SizeGB: round(float64(s.bytes)/1e9, 2), NoSize: s.noSize, Hours: round(s.seconds/3600, 2), Nights: len(s.nights)}
	for n := range s.nights {
		if t.FirstNight == "" || n < t.FirstNight {
			t.FirstNight = n
		}
		if n > t.LastNight {
			t.LastNight = n
		}
	}
	return t
}

// Sum returns the totals of frames.
func Sum(frames []store.Frame, loc *time.Location) Totals {
	var s sums
	for _, f := range frames {
		s.add(f, loc)
	}
	return s.totals()
}

// Summarize groups frames by the given properties, biggest groups first.
func Summarize(frames []store.Frame, by []string, root string, loc *time.Location) ([]Group, error) {
	value := map[string]func(store.Frame) string{
		"type":      func(f store.Frame) string { return f.FrameType },
		"object":    func(f store.Frame) string { return f.Object },
		"telescope": func(f store.Frame) string { return f.Telescope },
		"filter":    func(f store.Frame) string { return f.Filter },
		"night":     func(f store.Frame) string { return night(f, loc) },
		"month":     func(f store.Frame) string { return prefix(night(f, loc), 7) },
		"year":      func(f store.Frame) string { return prefix(night(f, loc), 4) },
		"folder": func(f store.Frame) string {
			rel, err := filepath.Rel(root, filepath.Dir(f.NasPath))
			if err != nil {
				return filepath.Dir(f.NasPath)
			}
			return rel
		},
	}
	if len(by) == 0 {
		by = []string{"type"}
	}
	for _, b := range by {
		if value[b] == nil {
			return nil, fmt.Errorf("can't group by %q: use type, object, telescope, filter, night, month, year or folder", b)
		}
	}
	type bucket struct {
		by map[string]string
		sums
	}
	buckets := map[string]*bucket{}
	for _, f := range frames {
		key := ""
		vals := make(map[string]string, len(by))
		for _, b := range by {
			v := value[b](f)
			vals[b] = v
			if b == "object" { // "M 31" and "M31" are one object
				v = universe.NormalizeName(v)
			}
			key += v + "\x00"
		}
		if buckets[key] == nil {
			buckets[key] = &bucket{by: vals}
		}
		buckets[key].add(f, loc)
	}
	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := buckets[keys[i]], buckets[keys[j]]
		if a.bytes != b.bytes {
			return a.bytes > b.bytes
		}
		return keys[i] < keys[j]
	})
	out := make([]Group, len(keys))
	for i, k := range keys {
		out[i] = Group{By: buckets[k].by, Totals: buckets[k].totals()}
	}
	return out, nil
}

func prefix(s string, n int) string {
	if len(s) < n {
		return s
	}
	return s[:n]
}

// Target is an object of the library: what was shot of it and what came of it.
type Target struct {
	Object     string   `json:"object"`
	Telescopes []string `json:"telescopes,omitempty"`
	Filters    []string `json:"filters,omitempty"`
	Lights     Totals   `json:"lights"`
	Stacks     int      `json:"stacks"`
	Pictures   int      `json:"pictures"`
	Public     int      `json:"publicPictures"`
}

// Targets sums up the library per object, most exposure first. Rejected
// frames don't count.
func Targets(frames []store.Frame, loc *time.Location) []Target {
	type acc struct {
		t              Target
		lights         sums
		scopes, filter map[string]bool
		pictures       map[string]bool
	}
	accs := map[string]*acc{}
	for _, f := range frames {
		key := universe.NormalizeName(f.Object)
		if f.Rejected || key == "" {
			continue
		}
		a := accs[key]
		if a == nil {
			a = &acc{t: Target{Object: f.Object}, scopes: map[string]bool{}, filter: map[string]bool{}, pictures: map[string]bool{}}
			accs[key] = a
		}
		switch f.FrameType {
		case store.FrameTypeLight:
			a.lights.add(f, loc)
			a.scopes[f.Telescope] = true
			a.filter[f.Filter] = true
		case store.FrameTypeStacked:
			a.t.Stacks++
		case store.FrameTypeProcessed, store.FrameTypeImage:
			// A FITS and its export, side by side, are one picture.
			stem := strings.TrimSuffix(f.NasPath, filepath.Ext(f.NasPath))
			if !a.pictures[stem] {
				a.pictures[stem] = true
				a.t.Pictures++
				if f.Public {
					a.t.Public++
				}
			}
		}
	}
	out := make([]Target, 0, len(accs))
	for _, a := range accs {
		a.t.Lights = a.lights.totals()
		a.t.Telescopes, a.t.Filters = names(a.scopes), names(a.filter)
		out = append(out, a.t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Lights.Hours != out[j].Lights.Hours {
			return out[i].Lights.Hours > out[j].Lights.Hours
		}
		return out[i].Object < out[j].Object
	})
	return out
}

func names(set map[string]bool) []string {
	var out []string
	for n := range set {
		if n != "" {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}
