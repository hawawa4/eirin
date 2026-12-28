package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/hawawa4/eirin/internal/store"
)

// fakeMeasurer installs an eirin-stack that "measures" every sub it is given
// and counts its runs in the returned file.
func fakeMeasurer(t *testing.T, a *App) (runs string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	dir := t.TempDir()
	exe, runs := filepath.Join(dir, "eirin-stack"), filepath.Join(dir, "runs")
	must(t, os.WriteFile(exe, []byte(`#!/bin/sh
echo run >> "`+runs+`"
echo '{"event":"start"}'
grep -o '"[^"]*\.fit"' "$3" | while read -r f; do
  case "$f" in
    *bad*) echo "{\"event\":\"frame\",\"file\":$f,\"error\":\"damaged\"}" ;;
    *) echo "{\"event\":\"frame\",\"file\":$f,\"fwhm\":4.5,\"roundness\":0.9,\"background\":0.05,\"stars\":300,\"reg_stars\":200}" ;;
  esac
done
echo '{"event":"done","ok":true,"seconds":0}'
`), 0o755))
	must(t, a.SetNativeStackerPath(exe))
	return runs
}

func TestMeasureFrames(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	runs := fakeMeasurer(t, a)
	proj := t.TempDir()
	_, err := a.store().CreateProject("s", "", proj, store.ProjectKindStandard)
	must(t, err)
	for _, n := range []string{"a.fit", "b.fit", "bad.fit", "notes.txt"} {
		writeTestFile(t, filepath.Join(proj, "lights", n), "x")
	}
	writeTestFile(t, filepath.Join(proj, "darks", "d.fit"), "x")

	st, err := a.GetFrameStats(proj, nil)
	must(t, err)
	if st.Total != 3 || len(st.Measured) != 0 {
		t.Errorf("before = %+v", st)
	}
	st, err = a.MeasureFrames(context.Background(), proj, nil)
	must(t, err)
	want := FrameStat{FWHM: 4.5, Roundness: 0.9, Background: 0.05, Stars: 300, RegStars: 200}
	if st.Total != 3 || len(st.Measured) != 2 || st.Measured[0] != want {
		t.Errorf("measured = %+v", st)
	}
	st, _ = a.GetFrameStats(proj, nil)
	if len(st.Measured) != 2 {
		t.Errorf("not remembered: %+v", st)
	}
	// Once every light is known, the stacker isn't run again.
	must(t, os.Remove(filepath.Join(proj, "lights", "bad.fit")))
	st, err = a.MeasureFrames(context.Background(), proj, nil)
	must(t, err)
	if b, _ := os.ReadFile(runs); st.Total != 2 || string(b) != "run\n" {
		t.Errorf("second pass: %+v, runs %q", st, b)
	}
}

func TestMeasureFramesNightly(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	fakeMeasurer(t, a)
	proj := t.TempDir()
	_, err := a.store().CreateProject("n", "", proj, store.ProjectKindNightly)
	must(t, err)
	for _, n := range []string{"2026-12-01_M_1/lights/a.fit", "2026-12-02_M_1/lights/b.fit", "2026-12-03_M_1/lights/c.fit"} {
		writeTestFile(t, filepath.Join(proj, "nights", n), "x")
	}
	st, err := a.MeasureFrames(context.Background(), proj, []string{"2026-12-01_M_1", "2026-12-03_M_1"})
	must(t, err)
	sets := map[string]int{}
	for _, f := range st.Measured {
		sets[f.Set]++
	}
	if st.Total != 2 || sets["2026-12-01_M_1"] != 1 || sets["2026-12-03_M_1"] != 1 {
		t.Errorf("chosen nights = %+v", st)
	}
}

func TestMeasureFramesWithoutStacker(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	t.Setenv("PATH", t.TempDir())
	proj := t.TempDir()
	_, err := a.store().CreateProject("s", "", proj, store.ProjectKindStandard)
	must(t, err)
	writeTestFile(t, filepath.Join(proj, "lights", "a.fit"), "x")
	if st, err := a.MeasureFrames(context.Background(), proj, nil); err == nil || st.Total != 1 {
		t.Errorf("no stacker: %+v, %v", st, err)
	}
}
