package store

import "testing"

func TestSessionStacks(t *testing.T) {
	s := newTestStore(t)
	id, err := s.AddSessionStack(SessionStackRow{ProjectID: 7, SessionKey: "2026-06-05_M_100_S50_IRCUT", StackPath: "/nas/a.fit", StackCount: 28, Subs: 30, Livetime: 560})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSessionStack(SessionStackRow{ProjectID: 8, SessionKey: "other", StackPath: "/nas/b.fit"}); err != nil {
		t.Fatal(err)
	}
	must(t, s.MarkSessionStackSubsDeleted(id))
	rows, err := s.ListSessionStacks(7)
	if err != nil || len(rows) != 1 || rows[0].Subs != 30 {
		t.Fatalf("rows = %v, %v", rows, err)
	}
	r := rows[0]
	if r.StackCount != 28 || r.Livetime != 560 || !r.SubsDeleted || r.CreatedAt == "" || r.SessionKey != "2026-06-05_M_100_S50_IRCUT" {
		t.Errorf("row = %+v", r)
	}
}

func TestDeletedSubs(t *testing.T) {
	s := newTestStore(t)
	must(t, s.AddDeletedSubs([]DeletedSub{
		{FileHash: "h1", NasPath: "/nas/a.fit", StackPath: "/nas/s.fit"},
		{FileHash: "", NasPath: "/nas/nohash.fit"}, // skipped
	}))
	must(t, s.AddDeletedSubs([]DeletedSub{{FileHash: "h1", NasPath: "/nas/a2.fit"}})) // upsert
	must(t, s.AddDeletedSubs(nil))
	hashes, err := s.GetDeletedSubHashes()
	if err != nil || len(hashes) != 1 || !hashes["h1"] {
		t.Errorf("hashes = %v, %v", hashes, err)
	}
}
