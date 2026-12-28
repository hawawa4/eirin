package mcpserver

import (
	"reflect"
	"testing"
	"time"

	"github.com/hawawa4/eirin/internal/store"
)

func lib() []store.Frame {
	light := func(path, object, date string, mb int64) store.Frame {
		return store.Frame{NasPath: path, FrameType: "light", Object: object, DateObs: date, ExpTime: 1800, FileSize: mb * 1e6, Telescope: "Seestar S50", Filter: "LP"}
	}
	rejected := light("/lib/M31/r.fit", "M31", "2025-01-02T21:00:00", 5)
	rejected.Rejected = true
	return []store.Frame{
		light("/lib/M31/a.fit", "M 31", "2025-01-01T23:00:00", 10),
		light("/lib/M31/b.fit", "m31", "2025-01-02T03:00:00", 10), // same night as a
		light("/lib/M31b/c.fit", "NGC 7000", "2026-05-01T23:00:00", 30),
		rejected,
		{NasPath: "/lib/pics/M31_final.fit", FrameType: "processed", Object: "M31", FileSize: 1e6, Public: true},
		{NasPath: "/lib/pics/M31_final.png", FrameType: "image", Object: "M31", FileSize: 1e6, Public: true},
	}
}

func TestFrameFilter(t *testing.T) {
	yes := true
	ra, dec, far := 10.7, 41.3, 200.0
	frames := lib()
	frames[0].RA, frames[0].Dec = &ra, &dec
	frames[1].RA, frames[1].Dec = &far, &dec
	for name, c := range map[string]struct {
		f    FrameFilter
		want int
	}{
		"all but rejected":    {FrameFilter{}, 5},
		"with rejected":       {FrameFilter{Rejected: RejectedInclude}, 6},
		"only rejected":       {FrameFilter{Rejected: RejectedOnly}, 1},
		"object, any writing": {FrameFilter{Object: "m_31", Types: []string{"light"}}, 2},
		// 03:00 UTC on the 2nd belongs to the night of the 1st.
		"to a night":     {FrameFilter{To: "2025-01-01"}, 2},
		"from a night":   {FrameFilter{From: "2025-01-02"}, 1},
		"folder":         {FrameFilter{Folder: "M31"}, 2}, // not M31b
		"folder, whole":  {FrameFilter{Folder: "/lib/M31/"}, 2},
		"the root":       {FrameFilter{Folder: "/lib"}, 5},
		"public":         {FrameFilter{Public: &yes}, 2},
		"big":            {FrameFilter{MinSizeMB: 20}, 1},
		"name":           {FrameFilter{Name: "FINAL"}, 2},
		"position":       {FrameFilter{RA: &ra, Dec: &dec, Radius: 0.5}, 1},
		"telescope part": {FrameFilter{Telescope: "s50"}, 3},
	} {
		got, err := c.f.Apply(frames, "/lib", time.UTC)
		if err != nil || len(got) != c.want {
			t.Errorf("%s: %d frames, want %d (%v)", name, len(got), c.want, err)
		}
	}
	for _, f := range []FrameFilter{{From: "2025"}, {To: "yesterday"}, {Rejected: "no"}, {Types: []string{"lights"}}, {RA: &ra}, {Radius: 1}} {
		if _, err := f.Apply(lib(), "/lib", time.UTC); err == nil {
			t.Errorf("%+v: no error", f)
		}
	}
}

func TestSummarize(t *testing.T) {
	groups, err := Summarize(lib()[:3], []string{"object", "year"}, "/lib", time.UTC)
	if err != nil || len(groups) != 2 {
		t.Fatalf("%+v (%v)", groups, err)
	}
	if g := groups[1]; g.By["year"] != "2025" || g.Frames != 2 || g.Hours != 1 || g.Nights != 1 || g.SizeGB != 0.02 {
		t.Errorf("M 31: %+v", g)
	}
	if _, err := Summarize(nil, []string{"colour"}, "/lib", time.UTC); err == nil {
		t.Error("unknown group accepted")
	}
}

func TestTargets(t *testing.T) {
	got := Targets(lib(), time.UTC)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	m31 := got[0]
	if m31.Lights.Frames != 2 || m31.Pictures != 1 || m31.Public != 1 || !reflect.DeepEqual(m31.Filters, []string{"LP"}) {
		t.Errorf("M 31: %+v", m31)
	}
	if got[1].Pictures != 0 {
		t.Errorf("NGC 7000: %+v", got[1])
	}
}
