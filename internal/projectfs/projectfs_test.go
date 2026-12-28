package projectfs

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/hawawa4/eirin/internal/store"
)

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSubdirFor(t *testing.T) {
	tests := []struct {
		frameType string
		want      string
		ok        bool
	}{
		{store.FrameTypeLight, DirLights, true},
		{store.FrameTypeDark, DirDarks, true},
		{store.FrameTypeFlat, DirFlats, true},
		{store.FrameTypeBias, DirBiases, true},
		{store.FrameTypeStacked, DirStacks, true},
		{store.FrameTypeProcessed, "", false},
		{store.FrameTypeImage, "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := SubdirFor(tt.frameType)
		if got != tt.want || ok != tt.ok {
			t.Errorf("SubdirFor(%q) = %q,%v want %q,%v", tt.frameType, got, ok, tt.want, tt.ok)
		}
		if tt.ok && FrameTypeForSubdir(got) != tt.frameType {
			t.Errorf("FrameTypeForSubdir(%q) != %q", got, tt.frameType)
		}
	}
	if IsFrameSubdir("process") {
		t.Error("process/ is not a frame subfolder")
	}
}

func TestCreate(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "projects", "M31_Ha")
	if err := Create(folder); err != nil {
		t.Fatal(err)
	}
	for _, d := range Subdirs {
		if info, err := os.Stat(filepath.Join(folder, d)); err != nil || !info.IsDir() {
			t.Errorf("%s/ not created", d)
		}
	}
	err := Create(folder)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("second Create err = %v, want 'already exists'", err)
	}
}

func TestAddFrameSymlinkSameSourceNoop(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	src := filepath.Join(nas, "Light_001.fit")
	writeFile(t, src, "a")

	r1, err := AddFrame(proj, DirLights, src, ModeSymlink)
	if err != nil || r1.Existed {
		t.Fatalf("first add: %+v %v", r1, err)
	}
	r2, err := AddFrame(proj, DirLights, src, ModeSymlink)
	if err != nil || !r2.Existed || r2.Path != r1.Path {
		t.Fatalf("second add: %+v %v", r2, err)
	}
	entries, _ := os.ReadDir(filepath.Join(proj, DirLights))
	if len(entries) != 1 {
		t.Errorf("entries = %d, want 1", len(entries))
	}
}

func TestAddFrameDifferentSourceGetsSuffix(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	a := filepath.Join(nas, "night1", "Light_001.fit")
	b := filepath.Join(nas, "night2", "Light_001.fit")
	c := filepath.Join(nas, "night3", "Light_001.fit")
	writeFile(t, a, "a")
	writeFile(t, b, "b")
	writeFile(t, c, "c")

	ra, _ := AddFrame(proj, DirLights, a, ModeSymlink)
	rb, err := AddFrame(proj, DirLights, b, ModeSymlink)
	if err != nil {
		t.Fatal(err)
	}
	rc, _ := AddFrame(proj, DirLights, c, ModeSymlink)
	if filepath.Base(rb.Path) != "Light_001_2.fit" || filepath.Base(rc.Path) != "Light_001_3.fit" {
		t.Errorf("suffixed names = %s, %s", filepath.Base(rb.Path), filepath.Base(rc.Path))
	}
	// Original must still point to a.
	if got, _ := os.Readlink(ra.Path); got != a {
		t.Errorf("original link replaced: -> %s", got)
	}
	// Re-adding b finds its suffixed entry and is a no-op.
	if r, _ := AddFrame(proj, DirLights, b, ModeSymlink); !r.Existed || r.Path != rb.Path {
		t.Errorf("re-add b = %+v", r)
	}
}

func TestAddFrameSymlinkCollisionDoesNotHash(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	a := filepath.Join(nas, "n1", "Light_001.fit")
	b := filepath.Join(nas, "n2", "Light_001.fit")
	writeFile(t, a, "same size")
	writeFile(t, b, "same size")
	calls := 0
	orig := hashFull
	hashFull = func(p string) (string, error) { calls++; return orig(p) }
	t.Cleanup(func() { hashFull = orig })

	if _, err := AddFrame(proj, DirLights, a, ModeSymlink); err != nil {
		t.Fatal(err)
	}
	r, err := AddFrame(proj, DirLights, b, ModeSymlink)
	if err != nil || r.Existed || filepath.Base(r.Path) != "Light_001_2.fit" {
		t.Fatalf("r = %+v err = %v", r, err)
	}
	if r, _ := AddFrame(proj, DirLights, b, ModeSymlink); !r.Existed {
		t.Error("re-adding b should be a no-op")
	}
	if calls != 0 {
		t.Errorf("hashFull called %d times for symlink collisions, want 0", calls)
	}
}

func TestAddFrameCopyModeHashesSourceOnce(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	src := filepath.Join(nas, "Dark_001.fit")
	writeFile(t, src, "aaaa")
	// Two same-size, different-content copies occupy the first slots.
	writeFile(t, filepath.Join(proj, DirDarks, "Dark_001.fit"), "bbbb")
	writeFile(t, filepath.Join(proj, DirDarks, "Dark_001_2.fit"), "cccc")
	srcHashes := 0
	orig := hashFull
	hashFull = func(p string) (string, error) {
		if p == src {
			srcHashes++
		}
		return orig(p)
	}
	t.Cleanup(func() { hashFull = orig })

	r, err := AddFrame(proj, DirDarks, src, ModeCopy)
	if err != nil || r.Existed || filepath.Base(r.Path) != "Dark_001_3.fit" {
		t.Fatalf("r = %+v err = %v", r, err)
	}
	if srcHashes != 1 {
		t.Errorf("source hashed %d times, want 1", srcHashes)
	}
}

func TestAddFrameCopyMode(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	a := filepath.Join(nas, "x", "Dark_001.fit")
	b := filepath.Join(nas, "y", "Dark_001.fit")
	writeFile(t, a, "same")
	writeFile(t, b, "diff")

	r1, err := AddFrame(proj, DirDarks, a, ModeCopy)
	if err != nil {
		t.Fatal(err)
	}
	if lst, _ := os.Lstat(r1.Path); !lst.Mode().IsRegular() {
		t.Error("copy mode should create a regular file")
	}
	if r, _ := AddFrame(proj, DirDarks, a, ModeCopy); !r.Existed {
		t.Error("identical copy should be a no-op")
	}
	if r, _ := AddFrame(proj, DirDarks, b, ModeCopy); r.Existed || filepath.Base(r.Path) != "Dark_001_2.fit" {
		t.Errorf("different content = %+v", r)
	}
}

func TestAddFrameErrors(t *testing.T) {
	proj := t.TempDir()
	if _, err := AddFrame(proj, DirLights, "/nonexistent/x.fit", ModeSymlink); err == nil {
		t.Error("missing source should fail")
	}
	src := filepath.Join(t.TempDir(), "a.fit")
	writeFile(t, src, "a")
	if _, err := AddFrame(proj, DirLights, src, "hardlink"); err == nil {
		t.Error("bad mode should fail")
	}
}

func TestAddFrameReplacesDanglingLink(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	src := filepath.Join(nas, "Light_001.fit")
	writeFile(t, src, "a")
	dangling := filepath.Join(proj, DirLights, "Light_001.fit")
	_ = os.MkdirAll(filepath.Dir(dangling), 0o755)
	if err := os.Symlink(filepath.Join(nas, "gone.fit"), dangling); err != nil {
		t.Fatal(err)
	}
	r, err := AddFrame(proj, DirLights, src, ModeSymlink)
	if err != nil || r.Path != dangling {
		t.Fatalf("got %+v %v", r, err)
	}
	if got, _ := os.Readlink(dangling); got != src {
		t.Errorf("link -> %s, want %s", got, src)
	}
}

func TestListFramesAllSubdirsAndLegacy(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	light := filepath.Join(nas, "Light_001.fit")
	legacyDark := filepath.Join(nas, "Dark_001.fit")
	flat := filepath.Join(nas, "Flat_001.fit")
	for _, p := range []string{light, legacyDark, flat} {
		writeFile(t, p, filepath.Base(p))
	}
	// Legacy layout: dark symlinked into lights/.
	if _, err := AddFrame(proj, DirLights, light, ModeSymlink); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFrame(proj, DirLights, legacyDark, ModeSymlink); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFrame(proj, DirFlats, flat, ModeSymlink); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(proj, "result.fit"), "output") // root output: ignored

	entries, err := ListFrames(proj)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Subdir+"/"+e.Name+"->"+filepath.Base(e.SourcePath))
	}
	sort.Strings(got)
	want := []string{"flats/Flat_001.fit->Flat_001.fit", "lights/Dark_001.fit->Dark_001.fit", "lights/Light_001.fit->Light_001.fit"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("entries = %v, want %v", got, want)
	}
	for _, e := range entries {
		if want := filepath.Join(nas, e.Name); e.SourcePath != want {
			t.Errorf("%s: SourcePath = %s, want %s", e.Name, e.SourcePath, want)
		}
	}
}

// Listing reads the links, not what they point at: a target that is gone (or
// a NAS that doesn't answer) changes nothing.
func TestListFramesDoesNotFollowLinks(t *testing.T) {
	proj := t.TempDir()
	lights := filepath.Join(proj, DirLights)
	if err := os.MkdirAll(lights, 0o750); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "gone", "Light_001.fit")
	for name, target := range map[string]string{"a.fit": gone, "b.fit": "../flats/x.fit"} {
		if err := os.Symlink(target, filepath.Join(lights, name)); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(lights, "copy.fit"), "copy")
	entries, err := ListFrames(proj)
	if err != nil || len(entries) != 3 {
		t.Fatalf("ListFrames = %+v, %v", entries, err)
	}
	for i, want := range []string{gone, filepath.Join(proj, "flats", "x.fit"), filepath.Join(lights, "copy.fit")} {
		if entries[i].SourcePath != want {
			t.Errorf("%s: SourcePath = %s, want %s", entries[i].Name, entries[i].SourcePath, want)
		}
	}
}

// A frame named through another path to the same file is still found.
func TestRemoveFramesThroughAlias(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	a := filepath.Join(nas, "Light_001.fit")
	writeFile(t, a, "a")
	alias := filepath.Join(t.TempDir(), "nas")
	if err := os.Symlink(nas, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFrame(proj, DirLights, filepath.Join(alias, "Light_001.fit"), ModeSymlink); err != nil {
		t.Fatal(err)
	}
	if failed, err := RemoveFrames(proj, []string{a}); err != nil || failed != 0 {
		t.Fatalf("RemoveFrames: %d, %v", failed, err)
	}
	if left, _ := ListFrames(proj); len(left) != 0 {
		t.Errorf("after remove: %+v", left)
	}
}

func TestRemoveFrames(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	a := filepath.Join(nas, "n1", "Light_001.fit")
	b := filepath.Join(nas, "n2", "Light_001.fit")
	d := filepath.Join(nas, "Dark_001.fit")
	writeFile(t, a, "a")
	writeFile(t, b, "b")
	writeFile(t, d, "d")
	_, _ = AddFrame(proj, DirLights, a, ModeSymlink)
	rb, _ := AddFrame(proj, DirLights, b, ModeSymlink) // Light_001_2.fit
	_, _ = AddFrame(proj, DirDarks, d, ModeSymlink)

	failed, err := RemoveFrames(proj, []string{b, d})
	if err != nil || failed != 0 {
		t.Fatalf("RemoveFrames: failed=%d err=%v", failed, err)
	}
	if _, err := os.Lstat(rb.Path); err == nil {
		t.Error("suffixed entry for b not removed")
	}
	if _, err := os.Lstat(filepath.Join(proj, DirLights, "Light_001.fit")); err != nil {
		t.Error("entry for a (same basename, different source) was removed")
	}
	if _, err := os.Lstat(filepath.Join(proj, DirDarks, "Dark_001.fit")); err == nil {
		t.Error("dark entry not removed")
	}
	for _, p := range []string{a, b, d} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("NAS file %s was touched", p)
		}
	}
}

func TestRemoveFramesCopyByLocalPath(t *testing.T) {
	nas, proj := t.TempDir(), t.TempDir()
	src := filepath.Join(nas, "Bias_001.fit")
	writeFile(t, src, "b")
	r, _ := AddFrame(proj, DirBiases, src, ModeCopy)
	if failed, err := RemoveFrames(proj, []string{r.Path}); err != nil || failed != 0 {
		t.Fatal(err)
	}
	if _, err := os.Lstat(r.Path); err == nil {
		t.Error("copied entry not removed")
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("NAS source removed")
	}
}

func TestCopyNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeFile(t, src, "new")
	writeFile(t, dst, "old")
	if err := CopyNoOverwrite(src, dst); err == nil {
		t.Fatal("expected error for existing destination")
	}
	if got, _ := os.ReadFile(dst); string(got) != "old" {
		t.Error("destination overwritten")
	}
}

func TestNightlySessions(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "projects", "M100_nights")
	if err := CreateNightly(folder); err != nil {
		t.Fatal(err)
	}
	if err := CreateNightly(folder); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("second CreateNightly err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(folder, DirLights)); err == nil {
		t.Error("a nightly project has no top-level lights/")
	}
	nas := filepath.Join(root, "nas")
	a := filepath.Join(nas, "Light_a.fit")
	b := filepath.Join(nas, "Light_b.fit")
	writeFile(t, a, "a")
	writeFile(t, b, "b")
	if _, err := AddFrame(folder, SessionLightsSubdir("2026-06-05_M_100_S50_IRCUT"), a, ModeSymlink); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFrame(folder, SessionLightsSubdir("2026-06-11_M_100_S50_IRCUT"), b, ModeSymlink); err != nil {
		t.Fatal(err)
	}
	sessions, err := ListSessions(folder)
	if err != nil || len(sessions) != 2 || sessions[0] != "2026-06-05_M_100_S50_IRCUT" {
		t.Fatalf("sessions = %v, %v", sessions, err)
	}
	all, err := ListFrames(folder)
	if err != nil || len(all) != 2 {
		t.Fatalf("ListFrames = %v, %v", all, err)
	}
	for _, e := range all {
		if e.Subdir != DirLights || e.Session == "" {
			t.Errorf("entry %+v should be a session light", e)
		}
	}
	one, err := ListSessionFrames(folder, "2026-06-11_M_100_S50_IRCUT")
	if err != nil || len(one) != 1 || one[0].SourcePath != b {
		t.Errorf("ListSessionFrames = %+v, %v", one, err)
	}
	if failed, err := RemoveFrames(folder, []string{a}); err != nil || failed != 0 {
		t.Fatalf("RemoveFrames: %d, %v", failed, err)
	}
	if left, _ := ListFrames(folder); len(left) != 1 {
		t.Errorf("after remove: %+v", left)
	}
	if _, err := os.Stat(a); err != nil {
		t.Error("the NAS file must stay")
	}
}

func TestListSessionsMissingFolder(t *testing.T) {
	s, err := ListSessions(t.TempDir())
	if err != nil || len(s) != 0 {
		t.Errorf("got %v, %v", s, err)
	}
}
