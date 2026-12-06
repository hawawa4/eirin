package framecheck

import (
	"fmt"
	"strings"
	"testing"
)

// night returns n good frames of one group with small natural variation.
func night(group string, n int) []Frame {
	out := make([]Frame, n)
	for i := range out {
		d := float64(i%5-2) * 0.01 // −2%…+2%
		out[i] = Frame{
			ID: fmt.Sprintf("%s-%02d", group, i), Group: group, Fallback: "project", Analyzed: true,
			FWHM: 3.0 * (1 + d), FWHMUnit: "px", Stars: int64(500 * (1 + d)), Background: 4000 * (1 + d),
		}
	}
	return out
}

func ids(s []Suspect) []string {
	out := make([]string, len(s))
	for i, x := range s {
		out[i] = x.ID
	}
	return out
}

func TestCheckFlagsOutliers(t *testing.T) {
	frames := night("n1", 20)
	frames[3].FWHM = 4.5         // +50%
	frames[7].Stars = 90         // −82%
	frames[11].Background = 6000 // +50%
	got := Check(frames)
	if len(got) != 3 {
		t.Fatalf("want 3 suspects, got %v", ids(got))
	}
	byID := map[string]Suspect{}
	for _, s := range got {
		byID[s.ID] = s
	}
	for id, metric := range map[string]string{"n1-03": MetricFWHM, "n1-07": MetricStars, "n1-11": MetricBackground} {
		s, ok := byID[id]
		if !ok || len(s.Issues) != 1 || s.Issues[0].Metric != metric {
			t.Errorf("%s: want one %s issue, got %+v", id, metric, s)
		}
	}
	if !strings.Contains(byID["n1-03"].Issues[0].Text, "+50%") {
		t.Errorf("FWHM text should give the difference: %q", byID["n1-03"].Issues[0].Text)
	}
	if !strings.Contains(byID["n1-07"].Issues[0].Text, "−82%") {
		t.Errorf("stars text should give the difference: %q", byID["n1-07"].Issues[0].Text)
	}
}

func TestCheckIgnoresSmallDifferences(t *testing.T) {
	// A very consistent night: 10% wider stars is many σ off, but not worth flagging.
	frames := night("n1", 20)
	for i := range frames {
		frames[i].FWHM = 3.0
	}
	frames[0].FWHM = 3.3
	if got := Check(frames); len(got) != 0 {
		t.Fatalf("want no suspects, got %v", ids(got))
	}
}

func TestCheckComparesWithinTheNight(t *testing.T) {
	// A whole night of worse seeing isn't an outlier: each night is its own group.
	frames := append(night("n1", 10), night("n2", 10)...)
	for i := 10; i < 20; i++ {
		frames[i].FWHM *= 1.6
	}
	if got := Check(frames); len(got) != 0 {
		t.Fatalf("want no suspects, got %v", ids(got))
	}
}

func TestCheckSmallGroupFallsBack(t *testing.T) {
	// Night n2 has 3 frames: too few on its own, so it's compared with the project.
	frames := append(night("n1", 10), night("n2", 3)...)
	frames[11].FWHM = 5
	got := Check(frames)
	if len(got) != 1 || got[0].ID != "n2-01" {
		t.Fatalf("want n2-01, got %v", ids(got))
	}
}

func TestCheckTooFewFrames(t *testing.T) {
	frames := night("n1", 4)
	frames[0].FWHM = 9
	if got := Check(frames); len(got) != 0 {
		t.Fatalf("want no suspects with 4 frames, got %v", ids(got))
	}
}

func TestCheckUnreadableFirst(t *testing.T) {
	frames := night("n1", 10)
	frames[2].FWHM = 6
	frames = append(frames, Frame{ID: "bad", Group: "n1", Failed: "no stars found"})
	frames = append(frames, Frame{ID: "pending", Group: "n1"}) // not analyzed yet: no opinion
	got := Check(frames)
	if len(got) != 2 || got[0].ID != "bad" || got[1].ID != "n1-02" {
		t.Fatalf("want [bad n1-02], got %v", ids(got))
	}
	if got[0].Issues[0].Metric != MetricUnreadable || !strings.Contains(got[0].Issues[0].Text, "no stars found") {
		t.Errorf("unreadable issue: %+v", got[0].Issues[0])
	}
}

func TestCheckOutliersDontHideEachOther(t *testing.T) {
	// A third of the night clouded over: the median and MAD still describe the clear part.
	frames := night("n1", 30)
	for i := 0; i < 9; i++ {
		frames[i].Stars = 100
	}
	if got := Check(frames); len(got) != 9 {
		t.Fatalf("want 9 suspects, got %v", ids(got))
	}
}
