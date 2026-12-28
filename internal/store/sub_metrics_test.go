package store

import (
	"fmt"
	"testing"
)

func TestSubMetrics(t *testing.T) {
	s := newTestStore(t)
	var ms []SubMetrics
	var paths []string
	for i := range 1000 { // more than one query's worth
		p := fmt.Sprintf("/nas/l%04d.fit", i)
		paths = append(paths, p)
		ms = append(ms, SubMetrics{NasPath: p, FWHM: float64(i), Roundness: 0.9, Background: 0.05, Stars: i, RegStars: 200})
	}
	if err := s.SaveSubMetrics(ms); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSubMetrics([]SubMetrics{{NasPath: paths[0], FWHM: 7}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSubMetrics(append(paths, "/nas/unknown.fit"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1000 || got[paths[999]] != ms[999] || got[paths[0]].FWHM != 7 {
		t.Errorf("got %d, last %+v, first %+v", len(got), got[paths[999]], got[paths[0]])
	}
	if got, err := s.GetSubMetrics(nil); err != nil || len(got) != 0 {
		t.Errorf("no paths = %v, %v", got, err)
	}
	if err := s.PruneToFinals(); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSubMetrics(paths); len(got) != 0 {
		t.Errorf("%d measurements reached the gallery's database", len(got))
	}
}
