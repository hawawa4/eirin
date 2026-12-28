package app

import (
	"testing"

	"github.com/hawawa4/eirin/internal/store"
)

func TestGetUniverse(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	st := a.store()
	at := func(ra, dec float64, object, date string) store.Frame {
		return store.Frame{FrameType: store.FrameTypeImage, Object: object, RA: ptr(ra), Dec: ptr(dec), DateObs: date}
	}
	m31a, m31b := "/nas/M31/old.png", "/nas/M31/new.png"
	tulip, private := "/nas/Tulip/tulip.png", "/nas/M42/m42.png"
	must(t, st.UpsertFrame(m31a, at(10.68, 41.27, "M 31", "2025-10-01T22:00:00")))
	must(t, st.UpsertFrame(m31b, at(10.69, 41.26, "Andromeda", "2026-10-01T22:00:00")))
	must(t, st.UpsertFrame(tulip, at(301.5, 35.3, "Sh2-101 Tulip", "2026-08-01T22:00:00")))
	must(t, st.UpsertFrame(private, at(83.8, -5.4, "M 42", "2026-01-01T22:00:00")))
	must(t, a.SetFilesPublic([]string{m31a, m31b, tulip}, true))
	for i, date := range []string{"2026-10-01T21:00:00", "2026-10-01T23:00:00", "2026-10-03T21:00:00"} {
		must(t, st.UpsertFrame("/nas/M31/lights/"+string(rune('a'+i))+".fit",
			store.Frame{FrameType: store.FrameTypeLight, Object: "M31", ExpTime: 1200, DateObs: date}))
	}
	must(t, a.SetObjectDistance("sh2101tulip", 4300))

	got := a.GetUniverse("/nas")
	if len(got) != 2 {
		t.Fatalf("targets = %+v, want M31 and the Tulip (M 42 is private)", got)
	}
	m31, tl := got[0], got[1]
	if m31.Key != "cat:M31 Andromeda Galaxy" || len(m31.Pictures) != 2 || m31.Pictures[0].Path != m31b {
		t.Errorf("M31 = %+v, want both pictures, newest first", m31)
	}
	if m31.Pictures[0].Name != "new.png" || m31.Pictures[0].ImgPath != m31b {
		t.Errorf("M31 picture = %+v", m31.Pictures[0])
	}
	if m31.Hours != 1 || m31.Nights != 2 {
		t.Errorf("M31 integration = %v h / %d nights, want 1 h / 2", m31.Hours, m31.Nights)
	}
	if tl.Key != "sh2101tulip" || tl.DistanceLY != 4300 || tl.DistSource != "user" {
		t.Errorf("Tulip = %+v, want the user's distance", tl)
	}

	if err := a.SetObjectDistance("pic:/nas/x.png", 10); err == nil {
		t.Error("an unnamed picture accepted a distance")
	}
	must(t, a.SetObjectDistance("sh2101tulip", 0))
	if got := a.GetUniverse("/nas"); got[1].DistanceLY != 0 {
		t.Errorf("Tulip distance = %v after clearing", got[1].DistanceLY)
	}
}
