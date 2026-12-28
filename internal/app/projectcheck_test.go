package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/store"
)

// checkFixture makes a standard project with n lights of one night,
// symlinked from the library, all analyzed with similar metrics except the
// ones at the indexes in unanalyzed.
func checkFixture(t *testing.T, n int, unanalyzed ...int) (*App, Project, []string) {
	t.Helper()
	skipInServer(t)
	a := newTestApp(t)
	root := t.TempDir()
	must(t, a.store().Set(store.KeyRootFolder, root))
	must(t, a.store().Set(store.KeyProjectsFolder, t.TempDir()))
	p, err := a.CreateProject("M 31", "", "")
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, n)
	for i := range paths {
		path := filepath.Join(root, "M 31_sub", fmt.Sprintf("Light_M 31_10.0s_IRCUT_20261105-2%05d.fit", i))
		writeTestFile(t, path, "x")
		must(t, a.store().UpsertFrame(path, store.Frame{
			FrameType: store.FrameTypeLight, Object: "M 31", Telescope: "Seestar S50", Filter: "IRCUT",
			ExpTime: 10, DateObs: fmt.Sprintf("2026-11-05T22:%02d:00", i),
		}))
		paths[i] = path
		if slices.Contains(unanalyzed, i) {
			continue
		}
		d := float64(i%3-1) * 0.01
		must(t, a.store().UpdateFrameQuality(path, store.FrameQuality{
			FWHM: 3 * (1 + d), FWHMUnit: "px", Background: 4000 * (1 + d), Noise: 50, StarCount: int64(500 * (1 + d)),
		}))
	}
	must(t, a.AddFramesToProject(p.Folder, paths, projectfs.ModeSymlink))
	return a, p, paths
}

func TestGetProjectCheck(t *testing.T) {
	// A cloud passes, one frame is unreadable, one isn't analyzed yet, one is rejected.
	a, p, paths := checkFixture(t, 12, 5, 6)
	must(t, a.store().UpdateFrameQuality(paths[2], store.FrameQuality{FWHM: 3, FWHMUnit: "px", Background: 4000, Noise: 50, StarCount: 60}))
	must(t, a.store().SetAnalysisFailed(paths[5], "no stars found"))
	must(t, a.store().RejectFrame(paths[7], ""))

	c, err := a.GetProjectCheck(p.Folder)
	if err != nil {
		t.Fatal(err)
	}
	if c.Lights != 11 || c.Analyzed != 9 || c.Failed != 1 || c.Pending != 1 {
		t.Errorf("counts = lights %d analyzed %d failed %d pending %d, want 11/9/1/1", c.Lights, c.Analyzed, c.Failed, c.Pending)
	}
	if len(c.Suspects) != 2 || c.Suspects[0].Frame.NasPath != paths[5] || c.Suspects[1].Frame.NasPath != paths[2] {
		t.Fatalf("suspects = %+v, want the unreadable frame then the clouded one", c.Suspects)
	}
	if c.Suspects[1].Issues[0].Metric != "stars" || c.Suspects[1].Issues[0].Text == "" {
		t.Errorf("clouded frame issue = %+v", c.Suspects[1].Issues)
	}

	// Keeping a frame hides it, and undoing brings it back.
	must(t, a.KeepProjectFrames(p.Folder, []string{paths[2]}))
	if c, _ = a.GetProjectCheck(p.Folder); len(c.Suspects) != 1 || c.Kept != 1 {
		t.Errorf("after keep: %d suspects, %d kept", len(c.Suspects), c.Kept)
	}
	must(t, a.UnkeepProjectFrames(p.Folder, []string{paths[2]}))
	if c, _ = a.GetProjectCheck(p.Folder); len(c.Suspects) != 2 || c.Kept != 0 {
		t.Errorf("after unkeep: %d suspects, %d kept", len(c.Suspects), c.Kept)
	}

	// Removed from the project: no longer checked.
	must(t, a.RemoveFramesFromProject(p.Folder, []string{paths[2]}))
	if c, _ = a.GetProjectCheck(p.Folder); len(c.Suspects) != 1 {
		t.Errorf("after removal: %d suspects, want 1", len(c.Suspects))
	}
}

func TestGetProjectCheckUnknownProject(t *testing.T) {
	a := newTestApp(t)
	if _, err := a.GetProjectCheck(t.TempDir()); err == nil {
		t.Error("want an error for a folder that isn't a project")
	}
}
