package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/store"
)

// stackQueueApp is an app with a library root holding M 42 subs from two
// nights (S50, IRCUT) and one night of M 31, and a projects folder.
func stackQueueApp(t *testing.T) (*App, string) {
	t.Helper()
	a := newTestApp(t)
	root, projects := t.TempDir(), t.TempDir()
	must(t, a.store().Set(store.KeyRootFolder, root))
	must(t, a.store().Set(store.KeyProjectsFolder, projects))

	now := time.Date(2026, 12, 6, 15, 0, 0, 0, time.Local)
	old := queueNow
	queueNow = func() time.Time { return now }
	t.Cleanup(func() { queueNow = old })

	add := func(name, object, dateObs string) {
		p := filepath.Join(root, object, name)
		writeTestFile(t, p, "fits")
		must(t, a.store().UpsertFrame(p, store.Frame{
			CachedAt: 1, FrameType: store.FrameTypeLight, Object: object,
			Telescope: "Seestar S50", Filter: "IRCUT", DateObs: dateObs, ExpTime: 10,
		}))
	}
	night := func(daysAgo int) string {
		return now.AddDate(0, 0, -daysAgo).Add(7 * time.Hour).UTC().Format("2006-01-02T15:04:05")
	}
	add("a1.fit", "M 42", night(5))
	add("a2.fit", "M 42", night(5))
	add("a3.fit", "M 42", night(2))
	add("b1.fit", "M 31", night(3))
	return a, projects
}

func TestStackQueueCreateDoneUndo(t *testing.T) {
	skipInServer(t)
	a, projectsFolder := stackQueueApp(t)

	q, err := a.GetStackQueue()
	must(t, err)
	if len(q.Entries) != 1 {
		t.Fatalf("want only M 42 (2 nights), got %+v", q.Entries)
	}
	e := q.Entries[0]
	if e.Object != "M 42" || e.Telescope != "S50" || e.Filter != "IRCUT" || e.Subs != 3 || len(e.Nights) != 2 {
		t.Errorf("entry = %+v", e)
	}
	if e.LastProject != nil {
		t.Errorf("no project made yet, got %+v", e.LastProject)
	}

	// Create twice: the second gets a free name; both have the 3 subs linked.
	for _, want := range []string{e.SuggestedName, e.SuggestedName + " 2"} {
		res, err := a.CreateStackQueueProjects([]StackQueueCreate{{Key: e.Key}}, store.ProjectKindNightly)
		must(t, err)
		if len(res) != 1 || res[0].Error != "" || res[0].Project == nil {
			t.Fatalf("create: %+v", res)
		}
		p := res[0].Project
		if p.Name != want || p.Kind != store.ProjectKindNightly || res[0].Added != 3 {
			t.Errorf("project %q kind %q added %d, want %q nightly 3", p.Name, p.Kind, res[0].Added, want)
		}
		if filepath.Dir(p.Folder) != projectsFolder {
			t.Errorf("folder %s not in the projects folder", p.Folder)
		}
		entries, err := projectfs.ListFrames(p.Folder)
		must(t, err)
		if len(entries) != 3 {
			t.Errorf("project has %d frames, want 3", len(entries))
		}
	}
	q, _ = a.GetStackQueue()
	if len(q.Entries) != 1 || q.Entries[0].LastProject == nil || q.Entries[0].LastProject.Name != e.SuggestedName+" 2" {
		t.Errorf("creating must not take the entry out of the queue, and must show the last project: %+v", q.Entries)
	}

	// The last project made from the entry is linked to it; others aren't.
	if ref, err := a.ProjectStackQueueEntry(q.Entries[0].LastProject.ID); err != nil || ref == nil || ref.Key != e.Key || ref.DoneDays <= 0 {
		t.Errorf("ProjectStackQueueEntry(last project) = %+v, %v", ref, err)
	}
	if ref, err := a.ProjectStackQueueEntry(q.Entries[0].LastProject.ID + 100); err != nil || ref != nil {
		t.Errorf("ProjectStackQueueEntry(unrelated) = %+v, %v", ref, err)
	}

	// Unknown entries fail on their own.
	res, err := a.CreateStackQueueProjects([]StackQueueCreate{{Key: "nope"}}, "")
	must(t, err)
	if res[0].Error == "" {
		t.Errorf("unknown key accepted: %+v", res)
	}

	// Done hides it; undo brings it back.
	must(t, a.MarkStackQueueDone(e.Key))
	q, _ = a.GetStackQueue()
	if len(q.Entries) != 0 || len(q.Done) != 1 || q.Done[0].Object != "M 42" {
		t.Fatalf("after done: entries %+v done %+v", q.Entries, q.Done)
	}
	must(t, a.UndoStackQueueDone([]string{e.Key}))
	q, _ = a.GetStackQueue()
	if len(q.Entries) != 1 || len(q.Done) != 0 {
		t.Errorf("after undo: entries %+v done %+v", q.Entries, q.Done)
	}

	// A project whose entry is done (or gone) has nothing to mark.
	must(t, a.MarkStackQueueDone(e.Key))
	if ref, _ := a.ProjectStackQueueEntry(q.Entries[0].LastProject.ID); ref != nil {
		t.Errorf("entry already done, got %+v", ref)
	}
	must(t, a.UndoStackQueueDone([]string{e.Key}))

	// Once the done period is over, the old nights don't count any more.
	must(t, a.MarkStackQueueDone(e.Key))
	queueNow = func() time.Time { return time.Date(2027, 1, 10, 15, 0, 0, 0, time.Local) }
	s := a.stackQueueSettings()
	s.WindowDays = 90
	_, err = a.SetStackQueueSettings(s)
	must(t, err)
	q, _ = a.GetStackQueue()
	if len(q.Entries) != 0 || len(q.Done) != 0 {
		t.Errorf("after the done period: entries %+v done %+v", q.Entries, q.Done)
	}
}

func TestStackQueueSettingsClamped(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	s, err := a.SetStackQueueSettings(StackQueueSettings{WindowDays: 60, MinNights: 3, DoneDays: -4, Kind: "nightly"})
	must(t, err)
	if s.DoneDays <= 0 {
		t.Errorf("DoneDays not clamped: %+v", s)
	}
	if got := a.stackQueueSettings(); got != s {
		t.Errorf("stored %+v, read back %+v", s, got)
	}
}

func TestStackQueueNeedsProjectsFolder(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	if _, err := a.CreateStackQueueProjects([]StackQueueCreate{{Key: "x"}}, ""); err == nil {
		t.Error("created without a projects folder")
	}
}

// TestStackQueueMergesNamesAtTheSameSpot: the Helix shot as "NGC 7293" one
// night and "C 63" the next is one entry, one project, one done mark.
func TestStackQueueMergesNamesAtTheSameSpot(t *testing.T) {
	skipInServer(t)
	a, _ := stackQueueApp(t)
	root := a.store().Load().RootFolder
	now := queueNow()
	at := func(name, object string, daysAgo int, ra, dec float64) {
		p := filepath.Join(root, object, name)
		writeTestFile(t, p, "fits")
		must(t, a.store().UpsertFrame(p, store.Frame{
			CachedAt: 1, FrameType: store.FrameTypeLight, Object: object,
			Telescope: "Seestar S50", Filter: "IRCUT", ExpTime: 10, RA: &ra, Dec: &dec,
			DateObs: now.AddDate(0, 0, -daysAgo).Add(7 * time.Hour).UTC().Format("2006-01-02T15:04:05"),
		}))
	}
	at("h1.fit", "NGC 7293", 4, 337.41, -20.84)
	at("h2.fit", "C 63", 1, 337.44, -20.85)
	at("h3.fit", "C 63", 1, 337.44, -20.85)

	q, err := a.GetStackQueue()
	must(t, err)
	var helix *StackQueueEntry
	for i := range q.Entries {
		if q.Entries[i].Object == "C 63" {
			helix = &q.Entries[i]
		}
	}
	if helix == nil || len(helix.Also) != 1 || helix.Also[0] != "NGC 7293" || helix.Subs != 3 || len(helix.Nights) != 2 {
		t.Fatalf("want one C 63 entry also tagged NGC 7293, got %+v", q.Entries)
	}

	res, err := a.CreateStackQueueProjects([]StackQueueCreate{{Key: helix.Key}}, "")
	must(t, err)
	if len(res) != 1 || res[0].Project == nil || res[0].Added != 3 {
		t.Fatalf("create: %+v", res)
	}
	p := res[0].Project
	if ref, err := a.ProjectStackQueueEntry(p.ID); err != nil || ref == nil || ref.Key != helix.Key {
		t.Errorf("ProjectStackQueueEntry = %+v, %v", ref, err)
	}

	// Done marks both names, listed as one; undo clears both.
	must(t, a.MarkStackQueueDone(helix.Key))
	q, _ = a.GetStackQueue()
	if len(q.Done) != 1 || len(q.Done[0].Keys) != 2 || len(q.Done[0].Also) != 1 {
		t.Fatalf("done = %+v", q.Done)
	}
	for _, e := range q.Entries {
		if e.Object == "C 63" || e.Object == "NGC 7293" {
			t.Errorf("a name of the done entry is still queued: %+v", e)
		}
	}
	must(t, a.UndoStackQueueDone(q.Done[0].Keys))
	q, _ = a.GetStackQueue()
	if len(q.Done) != 0 || len(q.Entries) != 2 {
		t.Errorf("after undo: entries %+v done %+v", q.Entries, q.Done)
	}

	// Kept apart, neither name has two nights.
	s := a.stackQueueSettings()
	s.SeparateNames = true
	_, err = a.SetStackQueueSettings(s)
	must(t, err)
	q, _ = a.GetStackQueue()
	if len(q.Entries) != 1 || q.Entries[0].Object != "M 42" {
		t.Errorf("separate names: %+v", q.Entries)
	}
}
