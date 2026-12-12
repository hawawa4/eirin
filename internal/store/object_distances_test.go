package store

import "testing"

func TestObjectDistances(t *testing.T) {
	s := newTestStore(t)
	must(t, s.SetObjectDistance("sh2101", 12000))
	must(t, s.SetObjectDistance("cat:M31 Andromeda Galaxy", 2.5e6))
	must(t, s.SetObjectDistance("sh2101", 11000))
	got, err := s.GetObjectDistances()
	must(t, err)
	if len(got) != 2 || got["sh2101"] != 11000 || got["cat:M31 Andromeda Galaxy"] != 2.5e6 {
		t.Fatalf("distances = %v", got)
	}
	must(t, s.SetObjectDistance("sh2101", 0))
	got, err = s.GetObjectDistances()
	must(t, err)
	if _, ok := got["sh2101"]; ok || len(got) != 1 {
		t.Errorf("after clearing: %v", got)
	}
}

func TestPruneToFinals_ObjectDistances(t *testing.T) {
	s := newTestStore(t)
	must(t, s.UpsertFrame("/nas/tulip.png", Frame{FrameType: FrameTypeImage, Object: "Sh2-101 Tulip"}))
	must(t, s.SetFramesPublic([]string{"/nas/tulip.png"}, true))
	must(t, s.UpsertFrame("/nas/secret.png", Frame{FrameType: FrameTypeImage, Object: "Secret_Thing"}))
	must(t, s.SetObjectDistance("sh2101tulip", 12000))
	must(t, s.SetObjectDistance("secretthing", 5))
	must(t, s.SetObjectDistance("cat:M31 Andromeda Galaxy", 2.5e6))

	must(t, s.PruneToFinals())

	got, err := s.GetObjectDistances()
	must(t, err)
	if got["sh2101tulip"] != 12000 || got["cat:M31 Andromeda Galaxy"] != 2.5e6 {
		t.Errorf("public names lost their distance: %v", got)
	}
	if _, ok := got["secretthing"]; ok {
		t.Error("the distance of a private picture's object was kept")
	}
}
