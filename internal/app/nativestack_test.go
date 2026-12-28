package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hawawa4/eirin/internal/nativestack"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// writeHeaderFITS writes a header-only FITS file (NAXIS = 0 data) with an
// image size and extra cards, enough for header readers.
func writeHeaderFITS(t *testing.T, path string, w, h int, cards ...string) {
	t.Helper()
	all := append([]string{
		fmt.Sprintf("%-8s= %20s", "SIMPLE", "T"),
		fmt.Sprintf("%-8s= %20d", "BITPIX", 16),
		fmt.Sprintf("%-8s= %20d", "NAXIS", 2),
		fmt.Sprintf("%-8s= %20d", "NAXIS1", w),
		fmt.Sprintf("%-8s= %20d", "NAXIS2", h),
	}, cards...)
	all = append(all, "END")
	var b strings.Builder
	for _, c := range all {
		fmt.Fprintf(&b, "%-80s", c)
	}
	for b.Len()%2880 != 0 {
		b.WriteByte(' ')
	}
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(b.String()), 0o644))
}

func TestNativeStackerPrefs(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	t.Setenv("PATH", t.TempDir())
	native := stacking.DefaultOptions()
	native.Engine = stacking.EngineNative
	if err := a.requireNativeStacker(native); err == nil || !strings.Contains(err.Error(), "eirin-stack not found") {
		t.Errorf("missing stacker: %v", err)
	}
	siril := stacking.DefaultOptions()
	siril.Engine = stacking.EngineSiril
	if err := a.requireNativeStacker(siril); err != nil {
		t.Errorf("siril engine needs no stacker: %v", err)
	}
	if _, err := a.NativeStackerDoctor(); err == nil {
		t.Error("doctor without a stacker")
	}

	exe := filepath.Join(t.TempDir(), "eirin-stack")
	must(t, os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755))
	must(t, a.SetNativeStackerPath(exe))
	if err := a.requireNativeStacker(native); err != nil || !a.CheckNativeStacker().Available {
		t.Errorf("configured stacker: %v", err)
	}
	if p := a.store().Load(); p.NativeStackerPath != exe {
		t.Errorf("prefs = %+v", p)
	}
}

// lightsAt adds lights pointing at the given (RA, Dec) to a new project,
// as symlinks to library frames of an S50 (1080×1920, 2.4"/px: a 0.72°
// short side).
func lightsAt(t *testing.T, a *App, pts [][2]float64) string {
	t.Helper()
	must(t, a.store().Set(store.KeyProjectsFolder, t.TempDir()))
	p, err := a.CreateProject(fmt.Sprintf("p%d", len(pts)), "", "")
	must(t, err)
	lib := t.TempDir()
	for i, pt := range pts {
		src := filepath.Join(lib, fmt.Sprintf("Light_%03d.fit", i))
		writeHeaderFITS(t, src, 1080, 1920)
		ra, dec, scale := pt[0], pt[1], 2.4
		must(t, a.store().UpsertFrame(src, store.Frame{FrameType: store.FrameTypeLight, Telescope: "S50", RA: &ra, Dec: &dec, PixelScale: &scale}))
		must(t, os.Symlink(src, filepath.Join(p.Folder, "lights", filepath.Base(src))))
	}
	return p.Folder
}

func TestNativeFraming(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	o := stacking.DefaultOptions()

	dithered := lightsAt(t, a, [][2]float64{{83.8, -5.4}, {83.81, -5.39}, {83.79, -5.41}, {83.8, -5.38}, {83.82, -5.4}})
	if f, d := a.nativeFraming(dithered, o); f != nativestack.FramingMin || !strings.Contains(d, "5 subs") {
		t.Errorf("dithered: %q %q", f, d)
	}
	full := o
	full.Framing = stacking.FramingFull
	if f, _ := a.nativeFraming(dithered, full); f != nativestack.FramingMax {
		t.Errorf("full: %q", f)
	}
	plan, err := a.GetStackPlan(dithered)
	must(t, err)
	if plan.Mosaic == nil || plan.Mosaic.Mosaic || plan.Mosaic.Pointings != 5 || plan.Mosaic.FieldDeg < 0.71 || plan.Mosaic.FieldDeg > 0.73 {
		t.Errorf("plan mosaic = %+v", plan.Mosaic)
	}

	// A 2×2 mosaic, panels 0.6° apart (most of the field).
	panels := lightsAt(t, a, [][2]float64{{83.5, -5.7}, {84.1, -5.7}, {83.5, -5.1}, {84.1, -5.1}, {83.5, -5.7}, {84.1, -5.1}})
	if f, _ := a.nativeFraming(panels, o); f != nativestack.FramingMosaic {
		t.Errorf("panels: %q", f)
	}
	o.Framing = stacking.FramingMin
	if f, d := a.nativeFraming(panels, o); f != nativestack.FramingMin || d != "chosen in the form" {
		t.Errorf("forced min: %q %q", f, d)
	}
	o.Framing = stacking.FramingMosaic
	if f, _ := a.nativeFraming(dithered, o); f != nativestack.FramingMosaic {
		t.Errorf("forced mosaic: %q", f)
	}

	// Too few positions: the stacker decides from the headers.
	few := lightsAt(t, a, [][2]float64{{10, 10}, {10, 10}})
	o.Framing = stacking.FramingAuto
	if f, d := a.nativeFraming(few, o); f != nativestack.FramingAuto || d != "" {
		t.Errorf("few: %q %q", f, d)
	}
	if plan, _ := a.GetStackPlan(few); plan.Mosaic != nil {
		t.Errorf("few: plan mosaic = %+v", plan.Mosaic)
	}
}
