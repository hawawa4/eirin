//go:build !server

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hawawa4/eirin/internal/importer"
	"github.com/hawawa4/eirin/internal/projectfs"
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

func TestDeleteSessionSubs(t *testing.T) {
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

	n, err := a.deleteSessionSubs(proj, key, "/nas/stack.fit")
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
func TestDeleteSessionSubsKeepsRecordsOfUnreachableFiles(t *testing.T) {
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

	n, err := a.deleteSessionSubs(proj, key, "/nas/stack.fit")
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
