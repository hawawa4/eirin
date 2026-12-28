package mcpserver

import (
	"testing"
	"time"

	"github.com/hawawa4/eirin/internal/store"
)

func TestGroupOldSubs(t *testing.T) {
	light := func(path, object, date string, exp float64) store.Frame {
		return store.Frame{NasPath: "/lib/" + path, FrameType: store.FrameTypeLight, Object: object, Telescope: "S50_1", Filter: "LP", DateObs: date, ExpTime: exp, FileSize: 4e9}
	}
	old, late := "2026-01-02T23:00:00", "2026-06-02T23:00:00"
	rejected := light("M 31_sub/r.fit", "M 31", old, 10)
	rejected.Rejected = true
	damaged := light("M 31_sub/d.fit", "M 31", old, 10)
	damaged.AnalysisError = "damaged"
	picture := store.Frame{NasPath: "/lib/M31_final.fit", FrameType: store.FrameTypeProcessed, Object: "M31"}
	export := store.Frame{NasPath: "/lib/M31_final.png", FrameType: store.FrameTypeImage, Object: "M31"}
	got := GroupOldSubs([]store.Frame{
		light("M 31_sub/a.fit", "M 31", old, 10), light("M 31_sub/b.fit", "M 31", old, 20), light("M 31_sub/c.fit", "M 31", "2026-01-05T01:00:00", 20),
		light("M 31_sub/later.fit", "M 31", late, 20), rejected, damaged, picture, export,
		light("M 31_mosaic_sub/a.fit", "M 31", old, 10),
		light("M 33_sub/a.fit", "M 33", late, 10), light("M 33_sub/b.fit", "M 33", "", 10),
	}, "2026-01-31", "/lib", time.UTC)
	if len(got) != 2 {
		t.Fatalf("%d targets: %+v", len(got), got)
	}
	g := got[0]
	if g.Key != "M 31_sub|M 31|S50_1|LP" || g.Folder != "M 31_sub" || g.Frames != 3 || len(g.Subs) != 3 || g.SizeGB != 12 || g.Nights != 2 {
		t.Errorf("%+v", g)
	}
	if g.Exposures["20s"] != 2 || g.Exposures["10s"] != 1 || g.Rejected != 1 || g.Later != 1 || g.Pictures != 1 {
		t.Errorf("%+v", g)
	}
	if len(g.Unreadable) != 1 || g.Unreadable[0] != "/lib/M 31_sub/d.fit" {
		t.Errorf("unreadable: %v", g.Unreadable)
	}
	if got[1].Folder != "M 31_mosaic_sub" || got[1].Frames != 1 {
		t.Errorf("mosaic: %+v", got[1])
	}
}
