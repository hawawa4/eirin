package store

import "testing"

func TestStackQueueState(t *testing.T) {
	s := newTestStore(t)

	if rows, err := s.ListStackQueue(); err != nil || len(rows) != 0 {
		t.Fatalf("empty: %v %v", rows, err)
	}
	if err := s.SetStackQueueProject("k1", "M 42", "S50", "IRCUT", 7); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStackQueueDone("k1", "M 42", "S50", "IRCUT", "2026-12-01T00:00:00Z", "2026-12-31T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStackQueueDone("k2", "M 31", "S30", "LP", "2026-12-02T00:00:00Z", "2027-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListStackQueue()
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]StackQueueRow{}
	for _, r := range rows {
		byKey[r.GroupKey] = r
	}
	k1 := byKey["k1"]
	if k1.LastProjectID != 7 || k1.DoneUntil != "2026-12-31T00:00:00Z" || k1.Object != "M 42" {
		t.Errorf("k1 = %+v (the done mark must keep the project, and vice versa)", k1)
	}
	if byKey["k2"].Filter != "LP" {
		t.Errorf("k2 = %+v", byKey["k2"])
	}

	if err := s.ClearStackQueueDone("k1"); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.ListStackQueue()
	for _, r := range rows {
		if r.GroupKey == "k1" && (r.DoneAt != "" || r.DoneUntil != "" || r.LastProjectID != 7) {
			t.Errorf("after clear: %+v", r)
		}
	}
}
