package stacking

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

// NoNight is the night of frames without a usable DATE-OBS.
const NoNight = "no-date"

// dateObsLayouts are the DATE-OBS forms seen in Seestar and Siril files.
// Without a zone, DATE-OBS is UTC (FITS standard).
var dateObsLayouts = []string{
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02",
}

// ParseDateObs parses a DATE-OBS value; ok is false if it isn't a date.
func ParseDateObs(dateObs string) (time.Time, bool) {
	s := strings.TrimSpace(dateObs)
	for _, l := range dateObsLayouts {
		if t, err := time.ParseInLocation(l, s, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// NightOf returns the observing night (YYYY-MM-DD of the evening it started)
// of a DATE-OBS, in loc: nights run from noon to noon local time, so a
// session that crosses midnight stays one night. NoNight if dateObs isn't a
// date.
func NightOf(dateObs string, loc *time.Location) string {
	t, ok := ParseDateObs(dateObs)
	if !ok {
		return NoNight
	}
	if loc == nil {
		loc = time.Local
	}
	return t.In(loc).Add(-12 * time.Hour).Format("2006-01-02")
}

// Session identifies one per-night stack: one night, one object, one
// telescope, one filter.
type Session struct {
	Night     string `json:"night"`
	Object    string `json:"object"`
	Telescope string `json:"telescope"` // model label ("S50"), or the raw tag if unknown
	Filter    string `json:"filter"`
}

// SessionOf builds the session of a light frame from its metadata.
func SessionOf(dateObs, object, telescope, filter string, loc *time.Location) Session {
	scope := DetectModel(telescope)
	if scope == "" {
		scope = strings.TrimSpace(telescope)
	}
	return Session{
		Night:     NightOf(dateObs, loc),
		Object:    strings.TrimSpace(object),
		Telescope: scope,
		Filter:    strings.ToUpper(strings.TrimSpace(filter)),
	}
}

// Key is the session's folder name inside a nightly project's nights/ folder,
// e.g. "2026-06-05_M_100_S50_IRCUT". It is unique per session.
func (s Session) Key() string {
	parts := []string{s.Night}
	for _, p := range []string{s.Object, s.Telescope, s.Filter} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return SafeName(strings.Join(parts, "_"))
}

var unsafeRe = regexp.MustCompile(`[^A-Za-z0-9.+-]+`)

// SafeName makes s usable as a file or folder name: runs of anything but
// letters, digits, '.', '+' and '-' become one "_".
func SafeName(s string) string {
	s = unsafeRe.ReplaceAllString(strings.TrimSpace(s), "_")
	return strings.Trim(s, "_.")
}

// StackInfo is what a stack's FITS header says about it.
type StackInfo struct {
	Object     string
	Telescope  string // TELESCOP
	Creator    string // CREATOR (e.g. "ZWO Seestar S50")
	Instrument string
	Filter     string
	ExpTime    float64 // seconds per sub
	DateObs    string
	StackCount int     // STACKCNT: subs that went into the stack (its merge weight)
	Livetime   float64 // LIVETIME: total exposure, seconds
}

// OutputStem names a stack file (without extension), e.g.
// "M_100_28x20s_2026-06-05_S50_IRCUT_night". night is the session night, or
// "" to use the night of the stack's DATE-OBS; suffix is "night" or "stack".
// The name keeps to what eirin's file-name parser reads back (count×exposure,
// date, telescope, filter) and avoids words that mark a processed image.
func OutputStem(info StackInfo, night, suffix string, loc *time.Location) string {
	parts := []string{}
	obj := SafeName(info.Object)
	if obj == "" {
		obj = "stack"
	}
	parts = append(parts, obj)
	if info.StackCount > 0 {
		if info.ExpTime > 0 {
			parts = append(parts, fmt.Sprintf("%dx%ss", info.StackCount, formatSeconds(info.ExpTime)))
		} else {
			parts = append(parts, fmt.Sprintf("%dsubs", info.StackCount))
		}
	}
	if night == "" {
		night = NightOf(info.DateObs, loc)
	}
	if night != "" && night != NoNight {
		parts = append(parts, night)
	}
	if m := DetectModel(info.Telescope, info.Creator, info.Instrument); m != "" {
		parts = append(parts, strings.ReplaceAll(m, " ", ""))
	}
	if f := SafeName(strings.ToUpper(info.Filter)); f != "" {
		parts = append(parts, f)
	}
	if suffix != "" {
		parts = append(parts, suffix)
	}
	return strings.Join(parts, "_")
}

// formatSeconds formats an exposure without a needless fraction: 20 → "20",
// 2.5 → "2.5".
func formatSeconds(s float64) string {
	if s == math.Trunc(s) {
		return fmt.Sprintf("%d", int64(s))
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", s), "0"), ".")
}
