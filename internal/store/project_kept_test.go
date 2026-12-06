package store

import "testing"

func TestProjectKeptFrames(t *testing.T) {
	s := newTestStore(t)
	p, err := s.CreateProject("M31", "", "/projects/m31", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateProject("M42", "", "/projects/m42", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.KeepProjectFrames(p.ID, []string{"/nas/a.fit", "/nas/b.fit", "/nas/a.fit"}); err != nil {
		t.Fatalf("KeepProjectFrames: %v", err)
	}
	if err := s.KeepProjectFrames(other.ID, []string{"/nas/c.fit"}); err != nil {
		t.Fatal(err)
	}
	kept, err := s.ProjectKeptFrames(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 2 || !kept["/nas/a.fit"] || !kept["/nas/b.fit"] {
		t.Fatalf("kept = %v, want a and b", kept)
	}

	if err := s.UnkeepProjectFrames(p.ID, []string{"/nas/a.fit"}); err != nil {
		t.Fatal(err)
	}
	if kept, _ = s.ProjectKeptFrames(p.ID); len(kept) != 1 || !kept["/nas/b.fit"] {
		t.Fatalf("after unkeep: %v, want b", kept)
	}

	if err := s.DeleteProject(p.ID); err != nil {
		t.Fatal(err)
	}
	if kept, _ = s.ProjectKeptFrames(p.ID); len(kept) != 0 {
		t.Errorf("deleting the project should drop its kept frames: %v", kept)
	}
	if kept, _ = s.ProjectKeptFrames(other.ID); len(kept) != 1 {
		t.Errorf("another project's kept frames must stay: %v", kept)
	}
}
