package store

import "testing"

func TestImageLinks(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetImageLink("/r/a.png", "/r/a.fit"); err != nil {
		t.Fatal(err)
	}
	// Another image takes the FITS over: the first one is let go.
	if err := s.SetImageLink("/r/b.png", "/r/a.fit"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetImageLink("/r/c.png", NoProc); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetImageLinks()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["/r/b.png"] != "/r/a.fit" || got["/r/c.png"] != NoProc {
		t.Errorf("links = %v", got)
	}
	if err := s.UpsertFrame("/r/b.png", Frame{FrameType: FrameTypeImage}); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameFrame("/r/b.png", "/r/b2.png"); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameFrame("/r/a.fit", "/r/a2.fit"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetImageLinks()
	if got["/r/b2.png"] != "/r/a2.fit" {
		t.Errorf("after renames: %v", got)
	}
	if err := s.ClearImageLink("/r/b2.png"); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.GetImageLinks(); len(got) != 1 {
		t.Errorf("after clear: %v", got)
	}
}
