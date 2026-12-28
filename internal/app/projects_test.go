package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hawawa4/eirin/internal/store"
)

func TestSanitizeFolderName(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"My Project", "My_Project"},
		{"NGC 1234 Ha 300s", "NGC_1234_Ha_300s"},
		{"valid-name_here", "valid-name_here"},
		{"M42", "M42"},
		// Special characters are collapsed to a single underscore
		{"special!@#chars", "special_chars"},
		{"a  b", "a_b"}, // consecutive spaces → one underscore
		// Underscores at edges are trimmed
		{"!leading", "leading"},
		{"trailing!", "trailing"},
		// Empty / whitespace-only → fallback
		{"", "project"},
		{"   ", "project"},
		// Hyphens are preserved (they are in the allowed set)
		{"my-project-2024", "my-project-2024"},
		// Only invalid chars → fallback after trim
		{"!!!!", "project"},
	}

	for _, tt := range tests {
		got := sanitizeFolderName(tt.input)
		if got != tt.want {
			t.Errorf("sanitizeFolderName(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func writeTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAddFramesToProjectRoutesByFrameType(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	nas, proj := t.TempDir(), t.TempDir()
	frames := map[string]string{
		"sub1.fit":   store.FrameTypeLight,
		"d.fit":      store.FrameTypeDark,
		"f.fit":      store.FrameTypeFlat,
		"b.fit":      store.FrameTypeBias,
		"stack.fit":  store.FrameTypeStacked,
		"render.png": store.FrameTypeImage,
	}
	var paths []string
	for name, ft := range frames {
		p := filepath.Join(nas, name)
		writeTestFile(t, p, name)
		if err := a.store().UpsertFrame(p, store.Frame{FrameType: ft}); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}

	res, err := a.AddFramesToProjectDetailed(proj, paths, "symlink")
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 5 || len(res.Skipped) != 1 {
		t.Errorf("result = %+v, want 5 added / 1 skipped", res)
	}
	for name, sub := range map[string]string{"sub1.fit": "lights", "d.fit": "darks", "f.fit": "flats", "b.fit": "biases", "stack.fit": "stacks"} {
		if _, err := os.Lstat(filepath.Join(proj, sub, name)); err != nil {
			t.Errorf("%s not in %s/", name, sub)
		}
	}

	// Re-adding is a no-op; only-unsupported selection is an error.
	if err := a.AddFramesToProject(proj, paths, "symlink"); err != nil {
		t.Errorf("re-add: %v", err)
	}
	if err := a.AddFramesToProject(proj, []string{filepath.Join(nas, "render.png")}, "symlink"); err == nil {
		t.Error("adding only an image should fail")
	}
	if err := a.AddFramesToProject(proj, paths, "bogus"); err == nil {
		t.Error("bad mode should fail")
	}
}

func TestAddFramesToProjectUnindexedFallsBackToPath(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	nas, proj := t.TempDir(), t.TempDir()
	p := filepath.Join(nas, "Flat_001.fit") // not in DB → classified by name
	writeTestFile(t, p, "x")
	if err := a.AddFramesToProject(proj, []string{p}, "symlink"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(proj, "flats", "Flat_001.fit")); err != nil {
		t.Error("unindexed flat not routed to flats/")
	}
}

func TestGetProjectLibraryFramesLegacyAndTypes(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	nas, proj := t.TempDir(), t.TempDir()
	light := filepath.Join(nas, "l.fit")
	dark := filepath.Join(nas, "d.fit")
	unknown := filepath.Join(nas, "u.fit")
	for _, p := range []string{light, dark, unknown} {
		writeTestFile(t, p, filepath.Base(p))
	}
	_ = a.store().UpsertFrame(light, store.Frame{FrameType: store.FrameTypeLight})
	_ = a.store().UpsertFrame(dark, store.Frame{FrameType: store.FrameTypeDark})
	// Legacy layout: everything in lights/, plus an unindexed frame in flats/.
	_ = os.MkdirAll(filepath.Join(proj, "lights"), 0o755)
	_ = os.MkdirAll(filepath.Join(proj, "flats"), 0o755)
	_ = os.Symlink(light, filepath.Join(proj, "lights", "l.fit"))
	_ = os.Symlink(dark, filepath.Join(proj, "lights", "d.fit"))
	_ = os.Symlink(unknown, filepath.Join(proj, "flats", "u.fit"))

	got := map[string]string{}
	frames, err := a.GetProjectLibraryFrames(proj)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		got[f.FileName] = f.FrameType
	}
	want := map[string]string{"l.fit": "light", "d.fit": "dark", "u.fit": "flat"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s frameType = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}

	names, _ := a.GetProjectFrames(proj)
	if len(names) != 3 {
		t.Errorf("GetProjectFrames = %v", names)
	}
	if err := a.RemoveFramesFromProject(proj, []string{dark}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(proj, "lights", "d.fit")); err == nil {
		t.Error("legacy dark in lights/ not removed")
	}
}

func TestCreateProjectFolderCollision(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	pf := t.TempDir()
	if err := a.store().Set(store.KeyProjectsFolder, pf); err != nil {
		t.Fatal(err)
	}
	p, err := a.CreateProject("M31 Ha", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"lights", "darks", "flats", "biases"} {
		if _, err := os.Stat(filepath.Join(p.Folder, d)); err != nil {
			t.Errorf("%s/ missing", d)
		}
	}
	if _, err := a.CreateProject("M31_Ha", "", ""); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("colliding project err = %v", err)
	}
	if list, _ := a.ListProjects(); len(list) != 1 {
		t.Errorf("projects in DB = %d, want 1", len(list))
	}
}

func TestDeleteProjectFolderOption(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	pf := t.TempDir()
	if err := a.store().Set(store.KeyProjectsFolder, pf); err != nil {
		t.Fatal(err)
	}

	keep, err := a.CreateProject("Keep", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteProject(keep.ID, false); err != nil {
		t.Fatalf("DeleteProject(keep folder): %v", err)
	}
	if _, err := os.Stat(keep.Folder); err != nil {
		t.Errorf("folder should stay when deleteFolder is false: %v", err)
	}

	gone, err := a.CreateProject("Gone", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteProject(gone.ID, true); err != nil {
		t.Fatalf("DeleteProject(delete folder): %v", err)
	}
	if _, err := os.Stat(gone.Folder); !os.IsNotExist(err) {
		t.Errorf("folder should be deleted (err=%v)", err)
	}
	if list, _ := a.ListProjects(); len(list) != 0 {
		t.Errorf("projects in DB = %d, want 0", len(list))
	}
}

func TestDeleteProjectRefusesFolderOutsideProjectsRoot(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	pf := t.TempDir()
	if err := a.store().Set(store.KeyProjectsFolder, pf); err != nil {
		t.Fatal(err)
	}
	p, err := a.CreateProject("Moved", "", "")
	if err != nil {
		t.Fatal(err)
	}
	// The projects folder setting changed since the project was created.
	if err := a.store().Set(store.KeyProjectsFolder, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteProject(p.ID, true); err == nil {
		t.Error("expected an error for a folder outside the projects folder")
	}
	if _, err := os.Stat(p.Folder); err != nil {
		t.Errorf("folder outside the projects root was touched: %v", err)
	}
	if list, _ := a.ListProjects(); len(list) != 1 {
		t.Errorf("project should stay listed after a refused delete, got %d", len(list))
	}
}

func TestImportOutputFilesNoOverwrite(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	proj, dest := t.TempDir(), t.TempDir()
	out1 := filepath.Join(proj, "result.png")
	out2 := filepath.Join(proj, "other.png")
	writeTestFile(t, out1, "new")
	writeTestFile(t, out2, "new2")
	writeTestFile(t, filepath.Join(dest, "result.png"), "old")

	res, err := a.ImportOutputFiles([]string{out1, out2}, dest)
	if err != nil {
		t.Fatalf("conflict should not be an error: %v", err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0] != "result.png" || len(res.Copied) != 0 {
		t.Fatalf("res = %+v, want conflict result.png and nothing copied", res)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "result.png")); string(got) != "old" {
		t.Error("existing NAS file overwritten")
	}
	if _, err := os.Stat(filepath.Join(dest, "other.png")); err == nil {
		t.Error("nothing should be copied when there is a conflict")
	}

	res, err = a.ImportOutputFiles([]string{out2}, dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Copied) != 1 || res.Copied[0] != "other.png" || len(res.Conflicts) != 0 {
		t.Errorf("res = %+v", res)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "other.png")); string(got) != "new2" {
		t.Error("non-conflicting file not copied")
	}
}

func TestImportOutputFilesDuplicateNamesConflict(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	proj, dest := t.TempDir(), t.TempDir()
	a1 := filepath.Join(proj, "a", "out.png")
	a2 := filepath.Join(proj, "b", "out.png")
	writeTestFile(t, a1, "1")
	writeTestFile(t, a2, "2")
	res, err := a.ImportOutputFiles([]string{a1, a2}, dest)
	if err != nil || len(res.Conflicts) != 1 || res.Conflicts[0] != "out.png" {
		t.Errorf("res = %+v err = %v", res, err)
	}
}

func TestImportOutputFilesRejectsBadDest(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	root := t.TempDir()
	if err := a.store().Set(store.KeyRootFolder, root); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "out.png")
	writeTestFile(t, src, "x")
	for _, dest := range []string{
		"relative/dir",
		filepath.Join(root, "..", "escape"),
		filepath.Join(t.TempDir(), "elsewhere"),
	} {
		if _, err := a.ImportOutputFiles([]string{src}, dest); err == nil {
			t.Errorf("dest %q accepted", dest)
		}
	}
	if res, err := a.ImportOutputFiles([]string{src}, filepath.Join(root, "M31")); err != nil || len(res.Copied) != 1 {
		t.Errorf("valid dest: res = %+v err = %v", res, err)
	}
}

func TestGetProjectOutputFilesSkipsFrameDirs(t *testing.T) {
	a := newTestApp(t)
	proj := t.TempDir()
	for _, d := range []string{"lights", "darks", "flats", "biases", "process"} {
		_ = os.MkdirAll(filepath.Join(proj, d), 0o755)
	}
	writeTestFile(t, filepath.Join(proj, "result.fit"), "x")
	files, err := a.GetProjectOutputFiles(proj)
	if err != nil || len(files) != 1 || files[0].Name != "result.fit" {
		t.Errorf("files = %+v err = %v", files, err)
	}
}

func TestGetProjectOutputFilesFrameType(t *testing.T) {
	a := newTestApp(t)
	proj := t.TempDir()
	want := map[string]string{
		"result.fit":     store.FrameTypeStacked,
		"M31_FINAL.fit":  store.FrameTypeProcessed,
		"m31-hero.png":   store.FrameTypeImage,
		"m31.tif":        store.FrameTypeImage,
		"siril.log":      "",
	}
	for name := range want {
		writeTestFile(t, filepath.Join(proj, name), "x")
	}
	files, err := a.GetProjectOutputFiles(proj)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.FrameType != want[f.Name] {
			t.Errorf("%s: frameType = %q, want %q", f.Name, f.FrameType, want[f.Name])
		}
	}
}

func TestNightlyProjectGroupsLightsBySession(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	must(t, a.store().Set(store.KeyProjectsFolder, t.TempDir()))
	p, err := a.CreateProject("M100 nights", "", store.ProjectKindNightly)
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != store.ProjectKindNightly {
		t.Errorf("kind = %q", p.Kind)
	}
	if _, err := os.Stat(filepath.Join(p.Folder, "nights")); err != nil {
		t.Error("nights/ missing")
	}
	if _, err := a.CreateProject("x", "", "weird"); err == nil {
		t.Error("unknown kind should fail")
	}

	nas := t.TempDir()
	add := func(name, dateObs, filter, ft string) string {
		path := filepath.Join(nas, name)
		writeTestFile(t, path, name)
		must(t, a.store().UpsertFrame(path, store.Frame{FrameType: ft, DateObs: dateObs, Object: "M 100", Telescope: "S50_e4256f5d", Filter: filter, ExpTime: 20}))
		return path
	}
	// The first two are one night either side of midnight (local noon cutoff,
	// whatever the machine's zone: 11h apart, both evening-ish UTC).
	paths := []string{
		add("a.fit", "2026-06-05T19:00:00", "IRCUT", store.FrameTypeLight),
		add("b.fit", "2026-06-05T19:30:00", "IRCUT", store.FrameTypeLight),
		add("c.fit", "2026-06-11T19:00:00", "IRCUT", store.FrameTypeLight),
		add("d.fit", "2026-06-11T19:10:00", "LP", store.FrameTypeLight),
		add("dark.fit", "2026-06-11T19:00:00", "", store.FrameTypeDark),
	}
	res, err := a.AddFramesToProjectDetailed(p.Folder, paths, "symlink")
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 4 || len(res.Skipped) != 1 {
		t.Errorf("result = %+v, want 4 added / 1 skipped (the dark)", res)
	}
	sessions, err := a.GetNightSessions(p.Folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 3 {
		t.Fatalf("sessions = %+v, want 3 (night × filter)", sessions)
	}
	byKey := map[string]NightSession{}
	for _, s := range sessions {
		byKey[s.Key] = s
	}
	first := sessions[len(sessions)-1] // oldest night last
	if first.Subs != 2 || first.Exposure != 40 || first.Object != "M 100" || first.Telescope != "S50" || first.Stack != nil {
		t.Errorf("first session = %+v", first)
	}
	if frames, _ := a.GetProjectLibraryFrames(p.Folder); len(frames) != 4 {
		t.Errorf("project frames = %d, want 4", len(frames))
	}
	if err := a.AddFramesToProject(p.Folder, []string{filepath.Join(nas, "dark.fit")}, "symlink"); err == nil || !strings.Contains(err.Error(), "per-night") {
		t.Errorf("dark only: err = %v", err)
	}
}

// Saving outputs publishes the processed ones only: never stacks or plain images
// (a PNG is always an image, whatever its name says).
func TestImportOutputFilesMarksOnlyProcessedPublic(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	proj, dest := t.TempDir(), t.TempDir()
	png := filepath.Join(proj, "M31_FINAL.png")
	writeTestFile(t, png, "x")
	if _, err := a.ImportOutputFiles([]string{png}, dest); err != nil {
		t.Fatal(err)
	}
	// FITS records, as indexing a processed result and a Siril stack gives.
	processed := filepath.Join(dest, "M31_FINAL.fit")
	stack := filepath.Join(dest, "r_stack.fit")
	must(t, a.store().UpsertFrame(processed, store.Frame{CachedAt: 1, FrameType: store.FrameTypeProcessed}))
	must(t, a.store().UpsertFrame(stack, store.Frame{CachedAt: 1, FrameType: store.FrameTypeStacked}))

	saved := filepath.Join(dest, "M31_FINAL.png")
	paths := []string{saved, processed, stack}
	must(t, a.markProcessedPublic(paths))
	frames, err := a.store().GetFrames(paths)
	must(t, err)
	want := map[string]bool{saved: false, processed: true, stack: false}
	for p, pub := range want {
		f, ok := frames[p]
		if !ok || f.Public != pub {
			t.Errorf("%s: indexed=%v public=%v, want public=%v", filepath.Base(p), ok, f.Public, pub)
		}
	}
	if f := frames[saved]; f.FrameType != store.FrameTypeImage {
		t.Errorf("saved PNG is %q, want image", f.FrameType)
	}
}
