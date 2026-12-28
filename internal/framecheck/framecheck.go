// Package framecheck finds light frames that look bad compared to the frames
// shot alongside them, from the quality metrics Siril measured (FWHM, star
// count, background), and says why in plain words.
//
// Frames are compared within their group (normally one night of one target,
// at one exposure), so a whole night with worse seeing isn't flagged, but a
// cloud passing through it is. A group with too few frames falls back to a
// wider one (normally the whole project at that exposure).
//
// Statistics are robust (median and MAD), so the bad frames themselves don't
// widen the spread they are measured against.
package framecheck

import (
	"fmt"
	"math"
	"sort"
)

// MinGroup is the fewest analyzed frames a group needs for its statistics to
// mean anything.
const MinGroup = 5

// Frame is one light frame and its measurements.
type Frame struct {
	ID string // the caller's key (the NAS path)
	// Group is the frames compared together first; Fallback the wider group
	// used when Group has fewer than MinGroup analyzed frames.
	Group    string
	Fallback string

	Analyzed bool
	// Failed is why Siril couldn't analyze the frame ("" = it could).
	Failed string

	FWHM       float64
	FWHMUnit   string
	Stars      int64
	Background float64
}

// Issue metrics.
const (
	MetricUnreadable = "unreadable"
	MetricFWHM       = "fwhm"
	MetricStars      = "stars"
	MetricBackground = "background"
)

// Issue is one reason a frame looks bad.
type Issue struct {
	Metric string `json:"metric"`
	// Text explains the issue to the user.
	Text string `json:"text"`
	// Value is the frame's measurement and Typical its group's median (both
	// zero for an unreadable frame).
	Value   float64 `json:"value"`
	Typical float64 `json:"typical"`
}

// Suspect is a frame that looks bad, with its issues.
type Suspect struct {
	ID     string  `json:"id"`
	Issues []Issue `json:"issues"`
	// Severity orders suspects, worst first: how many robust standard
	// deviations the worst measurement is off (unreadable frames come first).
	Severity float64 `json:"severity"`
}

// Thresholds: a measurement is an issue only when it is both far outside its
// group's spread (z, in robust standard deviations) and off by a margin that
// matters in practice (ratio to the median), so a very consistent night
// doesn't flag frames over differences nobody would see.
const (
	fwhmZ        = 3.0
	fwhmRatio    = 1.3 // 30% wider stars
	starsZ       = 3.0
	starsRatio   = 0.5 // half the stars
	minStars     = 30  // too few stars to compare below this (typical count)
	backgroundZ  = 4.0
	bgRatio      = 1.15 // 15% brighter (the median includes the sensor's offset)
	minRelSpread = 0.03 // the spread is at least 3% of the median
	unreadable   = 1000 // severity of a frame Siril couldn't read
)

// Check returns the frames that look bad, worst first.
func Check(frames []Frame) []Suspect {
	stats := groupStats(frames)
	var out []Suspect
	for _, f := range frames {
		var s Suspect
		switch {
		case f.Failed != "":
			s.Issues = []Issue{{
				Metric: MetricUnreadable,
				Text:   "Siril couldn't measure this frame (" + f.Failed + "). It may be damaged, or show no stars at all.",
			}}
			s.Severity = unreadable
		case f.Analyzed:
			s.Issues, s.Severity = issuesOf(f, stats)
		}
		if len(s.Issues) > 0 {
			s.ID = f.ID
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Severity > out[j].Severity })
	return out
}

func issuesOf(f Frame, stats map[string]*metricStats) ([]Issue, float64) {
	st := stats[f.Group]
	if st == nil || st.n < MinGroup {
		st = stats["\x00"+f.Fallback]
	}
	if st == nil || st.n < MinGroup {
		return nil, 0
	}
	var issues []Issue
	worst := 0.0
	unit := f.FWHMUnit
	if unit == "" {
		unit = "px"
	}

	if f.FWHM > 0 && st.fwhm.ok() {
		med := st.fwhm.median
		if z := st.fwhm.z(f.FWHM); z >= fwhmZ && f.FWHM >= fwhmRatio*med {
			issues = append(issues, Issue{
				Metric: MetricFWHM, Value: f.FWHM, Typical: med,
				Text: fmt.Sprintf("Soft or bloated stars: FWHM %.2f %s, typical %.2f %s (%s). Clouds, wind, dew or focus drift.",
					f.FWHM, unit, med, unit, percent(f.FWHM, med)),
			})
			worst = math.Max(worst, z)
		}
	}
	if st.stars.ok() && st.stars.median >= minStars {
		med := st.stars.median
		v := float64(f.Stars)
		if z := st.stars.z(v); z <= -starsZ && v <= starsRatio*med {
			issues = append(issues, Issue{
				Metric: MetricStars, Value: v, Typical: med,
				Text: fmt.Sprintf("Few stars: %d, typical %.0f (%s). Clouds, haze or something in the way.",
					f.Stars, med, percent(v, med)),
			})
			worst = math.Max(worst, -z)
		}
	}
	if f.Background > 0 && st.background.ok() {
		med := st.background.median
		if z := st.background.z(f.Background); z >= backgroundZ && f.Background >= bgRatio*med {
			issues = append(issues, Issue{
				Metric: MetricBackground, Value: f.Background, Typical: med,
				Text: fmt.Sprintf("Bright background: %s over typical. Clouds lit up, moonlight, dawn or a light nearby.",
					percent(f.Background, med)),
			})
			worst = math.Max(worst, z)
		}
	}
	return issues, worst
}

// percent formats v relative to ref, as "+37%" or "−75%".
func percent(v, ref float64) string {
	if ref == 0 {
		return "n/a"
	}
	p := math.Round((v/ref - 1) * 100)
	if p < 0 {
		return fmt.Sprintf("−%.0f%%", -p)
	}
	return fmt.Sprintf("+%.0f%%", p)
}

// metricStats are a group's statistics. Fallback groups are keyed with a
// leading NUL so they can't collide with a Group of the same name.
type metricStats struct {
	n                       int
	fwhm, stars, background robust
}

func groupStats(frames []Frame) map[string]*metricStats {
	type vals struct{ fwhm, stars, bg []float64 }
	byKey := map[string]*vals{}
	add := func(key string, f Frame) {
		v := byKey[key]
		if v == nil {
			v = &vals{}
			byKey[key] = v
		}
		if f.FWHM > 0 {
			v.fwhm = append(v.fwhm, f.FWHM)
		}
		v.stars = append(v.stars, float64(f.Stars))
		if f.Background > 0 {
			v.bg = append(v.bg, f.Background)
		}
	}
	for _, f := range frames {
		if !f.Analyzed || f.Failed != "" {
			continue
		}
		add(f.Group, f)
		add("\x00"+f.Fallback, f)
	}
	out := make(map[string]*metricStats, len(byKey))
	for k, v := range byKey {
		out[k] = &metricStats{
			n:          len(v.stars),
			fwhm:       robustOf(v.fwhm),
			stars:      robustOf(v.stars),
			background: robustOf(v.bg),
		}
	}
	return out
}

// robust is a median and a robust standard deviation (1.4826 × MAD, at
// least minRelSpread of the median).
type robust struct {
	n      int
	median float64
	sigma  float64
}

func (r robust) ok() bool { return r.n >= MinGroup && r.sigma > 0 }

func (r robust) z(v float64) float64 { return (v - r.median) / r.sigma }

func robustOf(vals []float64) robust {
	if len(vals) == 0 {
		return robust{}
	}
	med := median(vals)
	dev := make([]float64, len(vals))
	for i, v := range vals {
		dev[i] = math.Abs(v - med)
	}
	sigma := math.Max(1.4826*median(dev), minRelSpread*math.Abs(med))
	return robust{n: len(vals), median: med, sigma: sigma}
}

func median(vals []float64) float64 {
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 0 {
		return (s[n/2-1] + s[n/2]) / 2
	}
	return s[n/2]
}
