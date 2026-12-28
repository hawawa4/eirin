//go:build !server

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hawawa4/eirin/internal/importer"
	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

func TestStartStackValidation(t *testing.T) {
	a := newTestApp(t)
	must(t, a.store().Set(store.KeyProjectsFolder, t.TempDir()))
	std, err := a.CreateProject("std", "", "")
	if err != nil {
		t.Fatal(err)
	}
	nightly, err := a.CreateProject("nights", "", store.ProjectKindNightly)
	if err != nil {
		t.Fatal(err)
	}
	opts, _ := a.GetStackingOptions(std.Folder)
	if err := a.StartProjectStack(std.Folder, opts); err == nil || !strings.Contains(err.Error(), "nothing to stack") {
		t.Errorf("empty project: %v", err)
	}
	writeTestFile(t, filepath.Join(std.Folder, "lights", "one.fit"), "x")
	if err := a.StartProjectStack(std.Folder, opts); err == nil || !strings.Contains(err.Error(), "single light") {
		t.Errorf("one light: %v", err)
	}
	if err := a.StartProjectStack(nightly.Folder, opts); err == nil || !strings.Contains(err.Error(), "per-night") {
		t.Errorf("nightly as project: %v", err)
	}
	if err := a.StartNightStacks(std.Folder, []string{"k"}, opts); err == nil {
		t.Error("standard project as nightly should fail")
	}
	nopts, _ := a.GetStackingOptions(nightly.Folder)
	if err := a.StartNightStacks(nightly.Folder, nil, nopts); err == nil {
		t.Error("no sessions should fail")
	}
	nopts.Destination = "/somewhere/else"
	must(t, a.store().Set(store.KeyRootFolder, t.TempDir()))
	if err := a.StartNightStacks(nightly.Folder, []string{"k"}, nopts); err == nil || !strings.Contains(err.Error(), "outside the library") {
		t.Errorf("destination outside library: %v", err)
	}
	nopts.Destination = filepath.Join(a.store().Load().RootFolder, "stacks")
	if err := a.StartNightStacks(nightly.Folder, []string{"../x"}, nopts); err == nil {
		t.Error("path-like session should fail")
	}
	if err := a.StartNightStacks(nightly.Folder, []string{"2026-01-01_none"}, nopts); err == nil || !strings.Contains(err.Error(), "at least 2") {
		t.Errorf("empty session: %v", err)
	}
	if s := a.GetStackingStatus(); s.Phase != StackPhaseIdle {
		t.Errorf("status = %+v", s)
	}
}

func deleteNight(a *App, proj, key string) (int, error) {
	entries, err := projectfs.ListSessionFrames(proj, key)
	if err != nil {
		return 0, err
	}
	return a.deleteStackedSubs(entries, filepath.Join(projectfs.SessionDir(proj, key), projectfs.DirLights), "/nas/stack.fit")
}

func TestDeleteStackedSubs(t *testing.T) {
	a := newTestApp(t)
	root, proj, outside := t.TempDir(), t.TempDir(), t.TempDir()
	must(t, a.store().Set(store.KeyRootFolder, root))
	key := "2026-06-05_M_100_S50_IRCUT"
	sub := projectfs.SessionLightsSubdir(key)

	var subs []string
	for _, n := range []string{"a.fit", "b.fit"} {
		p := filepath.Join(root, "M 100_sub", n)
		writeTestFile(t, p, n)
		must(t, a.store().UpsertFrame(p, store.Frame{FrameType: store.FrameTypeLight}))
		subs = append(subs, p)
	}
	noHash := filepath.Join(root, "M 100_sub", "c.fit")
	writeTestFile(t, noHash, "c")
	must(t, a.store().UpsertFrame(noHash, store.Frame{FrameType: store.FrameTypeLight}))
	subs = append(subs, noHash)
	// Outside the library root: never deleted.
	foreign := filepath.Join(outside, "d.fit")
	writeTestFile(t, foreign, "d")
	must(t, a.store().UpsertFrame(foreign, store.Frame{FrameType: store.FrameTypeLight}))
	want := map[string]bool{}
	for _, s := range subs {
		h, err := importer.HashFilePrefix(s)
		must(t, err)
		want[h] = true
	}
	foreignHash, _ := importer.HashFilePrefix(foreign)
	for _, s := range append(subs, foreign) {
		if _, err := projectfs.AddFrame(proj, sub, s, projectfs.ModeSymlink); err != nil {
			t.Fatal(err)
		}
	}

	n, err := deleteNight(a, proj, key)
	if n != 3 {
		t.Errorf("deleted = %d, want 3", n)
	}
	if err == nil || !strings.Contains(err.Error(), "1 file(s) kept") {
		t.Errorf("err = %v, want a note about the kept file", err)
	}
	for _, s := range subs {
		if _, err := os.Stat(s); !os.IsNotExist(err) {
			t.Errorf("%s still on disk", s)
		}
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Error("file outside the library was deleted")
	}
	left, _ := a.store().GetFrames(append(subs, foreign))
	if len(left) != 1 {
		t.Errorf("frame records left = %d, want 1 (the foreign one)", len(left))
	}
	hashes, _ := a.store().GetDeletedSubHashes()
	if len(hashes) != 3 || hashes[foreignHash] {
		t.Errorf("tombstones = %v", hashes)
	}
	for h := range want {
		if !hashes[h] {
			t.Errorf("no tombstone for %s", h)
		}
	}
	entries, _ := projectfs.ListSessionFrames(proj, key)
	if len(entries) != 1 || entries[0].SourcePath != foreign {
		t.Errorf("session links left = %+v", entries)
	}
}

// With the library out of reach every sub looks gone already; none may lose
// its record (or be remembered as deleted) for that.
func TestDeleteStackedSubsKeepsRecordsOfUnreachableFiles(t *testing.T) {
	a := newTestApp(t)
	root, proj := t.TempDir(), t.TempDir()
	must(t, a.store().Set(store.KeyRootFolder, root))
	sub := filepath.Join(root, "Light_001.fit")
	must(t, os.WriteFile(sub, []byte("sub"), 0o644))
	must(t, a.store().UpsertFrame(sub, store.Frame{FrameType: store.FrameTypeLight}))
	key := "2026-06-05_M_100_S50_IRCUT"
	if _, err := projectfs.AddFrame(proj, projectfs.SessionLightsSubdir(key), sub, projectfs.ModeSymlink); err != nil {
		t.Fatal(err)
	}
	must(t, os.Rename(root, root+"-unmounted"))

	n, err := deleteNight(a, proj, key)
	if n != 0 || err == nil {
		t.Errorf("deleted = %d, err = %v, want nothing deleted and a note", n, err)
	}
	if left, _ := a.store().GetFrames([]string{sub}); len(left) != 1 {
		t.Error("the sub's record was removed")
	}
	if hashes, _ := a.store().GetDeletedSubHashes(); len(hashes) != 0 {
		t.Errorf("tombstones = %v", hashes)
	}
}

// The form's option keeps the subs unless the stack holds what it should.
func TestDeleteNightSubsKeepsWhatIsNotStacked(t *testing.T) {
	a := newTestApp(t)
	root := t.TempDir()
	must(t, a.store().Set(store.KeyRootFolder, root))
	projects := t.TempDir()
	proj, other := filepath.Join(projects, "n"), filepath.Join(projects, "o")
	id, err := a.store().CreateProject("n", "", proj, store.ProjectKindNightly)
	must(t, err)
	_, err = a.store().CreateProject("o", "", other, store.ProjectKindStandard)
	must(t, err)
	key := "2026-06-05_M_100_S50_IRCUT"
	add := func(name string) string {
		p := filepath.Join(root, name)
		writeTestFile(t, p, name)
		must(t, a.store().UpsertFrame(p, store.Frame{FrameType: store.FrameTypeLight}))
		if _, err := projectfs.AddFrame(proj, projectfs.SessionLightsSubdir(key), p, projectfs.ModeSymlink); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := add("a.fit")
	for i := range 19 {
		add(fmt.Sprintf("b%d.fit", i))
	}
	entries, err := projectfs.ListSessionFrames(proj, key)
	must(t, err)
	late := add("late.fit") // while the stack was running
	lights := filepath.Join(projectfs.SessionDir(proj, key), projectfs.DirLights)
	opts := stacking.DefaultOptions()
	try := func(stacked, unregistered int) (int, error) {
		return a.deleteNightSubs(id.ID, entries, lights, "/nas/stack.fit", stacked, unregistered, opts)
	}
	keeps := func(stacked, unregistered int, why string) {
		t.Helper()
		if n, err := try(stacked, unregistered); n != 0 || err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("deleted %d, %v; want a refusal with %q", n, err, why)
		}
	}
	keeps(18, 0, "only 18 of its 20 subs")
	keeps(0, 0, "only 0 of its 20 subs")
	opts.FilterRoundness = 80 // leaves few on purpose, but not because they don't align
	keeps(16, 2, "2 of its 20 subs couldn't be aligned")
	if _, err := projectfs.AddFrame(other, projectfs.DirLights, first, projectfs.ModeSymlink); err != nil {
		t.Fatal(err)
	}
	keeps(20, 0, `project "o"`)
	must(t, os.RemoveAll(other))
	if n, err := try(16, 1); n != 20 || err != nil {
		t.Errorf("deleted %d, %v", n, err)
	}
	if exists(first) || !exists(late) {
		t.Error("deleted the wrong subs")
	}
}
