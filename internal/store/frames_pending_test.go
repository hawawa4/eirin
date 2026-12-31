package store

import (
	"reflect"
	"testing"
)

func TestGetFramesToAnalyze(t *testing.T) {
	s := newTestStore(t)
	add := func(name, frameType, dateObs string) string {
		p := "/root/" + name
		must(t, s.UpsertFrame(p, Frame{Object: "M 42", FrameType: frameType, DateObs: dateObs}))
		return p
	}
	old := add("old.fit", FrameTypeLight, "2026-11-01T20:00:00")
	recent := add("recent.fit", FrameTypeLight, "2026-12-05T20:00:00")
	stack := add("stack.fit", FrameTypeStacked, "2026-12-01T20:00:00")
	add("dark.fit", FrameTypeDark, "2026-12-05T20:00:00")
	rejected := add("rejected.fit", FrameTypeLight, "2026-12-05T21:00:00")
	must(t, s.RejectFrame(rejected, "clouds"))
	analyzed := add("analyzed.fit", FrameTypeLight, "2026-12-05T22:00:00")
	must(t, s.UpdateFrameQuality(analyzed, FrameQuality{FWHM: 2}))
	failed := add("failed.fit", FrameTypeLight, "2026-12-05T23:00:00")
	must(t, s.SetAnalysisFailed(failed, "damaged"))
	must(t, s.UpsertFrame("/elsewhere/x.fit", Frame{FrameType: FrameTypeLight}))

	got, err := s.GetFramesToAnalyze("/root")
	must(t, err)
	var paths []string
	for _, f := range got {
		paths = append(paths, f.NasPath)
	}
	if want := []string{recent, stack, old}; !reflect.DeepEqual(paths, want) {
		t.Errorf("GetFramesToAnalyze = %v, want %v (newest first)", paths, want)
	}
}

func TestUnplacedFramesAndSetPointing(t *testing.T) {
	s := newTestStore(t)
	ra, dec, scale := 83.8, -5.4, 2.4
	none := "/root/none.fit"
	must(t, s.UpsertFrame(none, Frame{FrameType: FrameTypeLight}))
	placed := "/root/placed.fit"
	must(t, s.UpsertFrame(placed, Frame{FrameType: FrameTypeLight, RA: &ra, Dec: &dec, PixelScale: &scale}))
	solved := "/root/solved.fit"
	must(t, s.UpsertFrame(solved, Frame{FrameType: FrameTypeLight}))
	must(t, s.UpdateWCS(solved, WCSResult{RA: 1, Dec: 2, PixelScale: 2.4}))

	got, err := s.GetUnplacedFrames("/root")
	must(t, err)
	if len(got) != 1 || got[0].NasPath != none {
		t.Fatalf("GetUnplacedFrames = %+v, want only %s", got, none)
	}

	must(t, s.SetPointing(none, 10, 20))
	must(t, s.SetPointing(placed, 99, 99)) // already placed: kept
	must(t, s.SetPointing(solved, 99, 99)) // plate solved: kept
	frames, err := s.GetFrames([]string{none, placed, solved})
	must(t, err)
	if f := frames[none]; f.RA == nil || *f.RA != 10 || *f.Dec != 20 || f.PixelScale != nil {
		t.Errorf("pointing not stored: %+v", f)
	}
	if f := frames[placed]; *f.RA != ra {
		t.Errorf("existing position overwritten: %v", *f.RA)
	}
	if f := frames[solved]; *f.RA != 1 {
		t.Errorf("plate solve overwritten: %v", *f.RA)
	}
	if got, _ := s.GetUnplacedFrames("/root"); len(got) != 0 {
		t.Errorf("still unplaced: %+v", got)
	}
}

func TestFramesWithoutLivetime(t *testing.T) {
	s := newTestStore(t)
	known, old, light := "/root/known.fit", "/root/old.fit", "/root/light.fit"
	must(t, s.UpsertFrame(known, Frame{FrameType: FrameTypeProcessed, Livetime: 3590, StackCount: 186}))
	must(t, s.BatchUpsertFrames(map[string]Frame{
		old:   {FrameType: FrameTypeStacked},
		light: {FrameType: FrameTypeLight},
	}))
	// As migration 27 leaves the rows that were there before it.
	_, err := s.db.Exec(`UPDATE frames SET livetime=NULL WHERE nas_path IN (?, ?)`, old, light)
	must(t, err)

	got, err := s.GetFramesWithoutLivetime("/root")
	must(t, err)
	if len(got) != 1 || got[0].NasPath != old {
		t.Fatalf("GetFramesWithoutLivetime = %+v, want only %s", got, old)
	}
	must(t, s.SetLivetime(old, 0, 0)) // read, and the header doesn't say
	if got, _ := s.GetFramesWithoutLivetime("/root"); len(got) != 0 {
		t.Errorf("still listed after it was read: %+v", got)
	}
	frames, err := s.GetFrames([]string{known})
	must(t, err)
	if f := frames[known]; f.Livetime != 3590 || f.StackCount != 186 {
		t.Errorf("livetime not stored: %+v", f)
	}
}
