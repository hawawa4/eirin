package app

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hawawa4/eirin/internal/coverage"
	"github.com/hawawa4/eirin/internal/fits"
	"github.com/hawawa4/eirin/internal/store"
)

// writePointingFITS writes a 1×1 FITS file whose header carries cards.
func writePointingFITS(t *testing.T, path string, cards ...string) {
	t.Helper()
	all := append([]string{
		"SIMPLE  =                    T",
		"BITPIX  =                   16",
		"NAXIS   =                    2",
		"NAXIS1  =                    1",
		"NAXIS2  =                    1",
	}, cards...)
	var b strings.Builder
	for _, c := range append(all, "END") {
		fmt.Fprintf(&b, "%-80s", c)
	}
	for b.Len()%2880 != 0 {
		b.WriteByte(' ')
	}
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, append([]byte(b.String()), make([]byte, 2880)...), 0o644))
}

func TestHeaderPosition(t *testing.T) {
	// A real C 63 sub: the Seestar's JNow pointing, and where Siril solved it.
	root := t.TempDir()
	path := filepath.Join(root, "c63.fit")
	writePointingFITS(t, path,
		"RA      =           337.774995",
		"DEC     =              -20.695",
		"DATE-OBS= '2026-10-30T22:11:10.877331'",
		"TELESCOP= 'S50 Pro_8dc7900b'",
		"CREATOR = 'ZWO Seestar S50 Pro'")
	hdr, err := fits.ReadFITSHeader(path)
	must(t, err)
	var f store.Frame
	headerPosition(&f, hdr)
	if f.RA == nil || f.PixelScale != nil {
		t.Fatalf("pointing only: %+v", f)
	}
	if d := coverage.Separation(*f.RA, *f.Dec, 337.482146, -20.844056); d > 0.1 {
		t.Errorf("J2000 pointing %.4f, %.4f is %.3f° from the plate solve", *f.RA, *f.Dec, d)
	}

	// A header that states its equinox (Siril) is taken as is, with its WCS.
	f = store.Frame{}
	headerPosition(&f, &fits.FITSHeader{RA: 10, Dec: 20, PixelScale: 2.4, Rotation: 3,
		DateObs: "2026-10-30T22:11:10", Telescope: "S50 Pro_8dc7900b", Extra: map[string]any{"EQUINOX": 2000.0}})
	if f.RA == nil || *f.RA != 10 || *f.Dec != 20 || f.PixelScale == nil || *f.PixelScale != 2.4 || *f.Rotation != 3 {
		t.Errorf("WCS: %+v", f)
	}
	// Not a Seestar: taken as is.
	f = store.Frame{}
	headerPosition(&f, &fits.FITSHeader{RA: 10, Dec: 20, DateObs: "2026-10-30T22:11:10", Telescope: "RedCat 51"})
	if f.RA == nil || *f.RA != 10 {
		t.Errorf("other telescope: %+v", f)
	}
	// Nothing in the header.
	f = store.Frame{}
	headerPosition(&f, &fits.FITSHeader{})
	if f.RA != nil {
		t.Errorf("no position: %+v", f)
	}
}

func TestBackfillPointing(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	root := t.TempDir()
	sub := filepath.Join(root, "C 63_sub", "Light_C 63_20.0s_IRCUT_20261030-210000.fit")
	writePointingFITS(t, sub, "RA      =           337.774995", "DEC     =              -20.695",
		"DATE-OBS= '2026-10-30T22:11:10.877331'", "CREATOR = 'ZWO Seestar S50 Pro'")
	bare := filepath.Join(root, "dark.fit")
	writePointingFITS(t, bare)
	for _, p := range []string{sub, bare} {
		must(t, a.store().UpsertFrame(p, store.Frame{FrameType: store.FrameTypeLight, Object: "C 63"}))
	}

	if !a.backfillPointing(t.Context(), root) {
		t.Fatal("backfill didn't finish")
	}
	frames, err := a.store().GetFrames([]string{sub, bare})
	must(t, err)
	if f := frames[sub]; f.RA == nil || coverage.Separation(*f.RA, *f.Dec, 337.482146, -20.844056) > 0.1 {
		t.Errorf("sub not placed: %+v", f)
	}
	if f := frames[bare]; f.RA != nil {
		t.Errorf("frame without a pointing placed: %+v", f)
	}

	// Once per library: a second run reads nothing.
	must(t, os.Remove(sub))
	must(t, a.store().UpsertFrame(sub, store.Frame{FrameType: store.FrameTypeLight}))
	if !a.backfillPointing(t.Context(), root) {
		t.Fatal("second backfill didn't finish")
	}
	if v, _ := a.store().Get(store.KeyPointingBackfilled); v != root {
		t.Errorf("backfill not remembered: %q", v)
	}
}

func TestBackfillLivetime(t *testing.T) {
	skipInServer(t)
	root := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.NewStoreAt(dbPath)
	must(t, err)
	t.Cleanup(func() { _ = st.Close() })
	a := &App{}
	a.db.Store(st)
	pic := filepath.Join(root, "PROCESSED_M_96_186x10sec.fit")
	writePointingFITS(t, pic, "EXPTIME =                 10.0", "LIVETIME=               3590.0", "STACKCNT=                  186")
	must(t, a.store().UpsertFrame(pic, store.Frame{FrameType: store.FrameTypeProcessed}))
	// Indexed before the column was there.
	raw, err := sql.Open("sqlite", dbPath)
	must(t, err)
	_, err = raw.Exec(`UPDATE frames SET livetime=NULL, stack_count=0`)
	must(t, err)
	must(t, raw.Close())

	a.backfillLivetime(t.Context(), root)
	frames, err := a.store().GetFrames([]string{pic})
	must(t, err)
	if f := frames[pic]; f.Livetime != 3590 || f.StackCount != 186 {
		t.Errorf("livetime %v of %d subs, want 3590 of 186", f.Livetime, f.StackCount)
	}
}

// Before 2.10.0 a solved declination of -0.5° was stored as +0.5°.
func TestRepairDecSigns(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	root := t.TempDir()
	add := func(name string, stored float64, cards ...string) string {
		p := filepath.Join(root, name)
		writePointingFITS(t, p, append(cards, "EQUINOX =               2000.0")...)
		ra := 85.2
		must(t, a.store().UpsertFrame(p, store.Frame{FrameType: store.FrameTypeLight}))
		must(t, a.store().UpdateWCS(p, store.WCSResult{RA: ra, Dec: stored, PixelScale: 2.4}))
		return p
	}
	south := add("south.fit", 0.5, "RA      =                 85.3", "DEC     =                 -0.4")
	north := add("north.fit", 0.5, "RA      =                 85.3", "DEC     =                  0.4")
	far := add("far.fit", 0.5, "RA      =                 95.3", "DEC     =                 -0.4")
	silent := add("silent.fit", 0.5)
	for range 2 { // the second changes nothing more
		if !a.repairDecSigns(t.Context(), root) {
			t.Fatal("didn't finish")
		}
	}
	frames, err := a.store().GetFrames([]string{south, north, far, silent})
	must(t, err)
	for p, want := range map[string]float64{south: -0.5, north: 0.5, far: 0.5, silent: 0.5} {
		if got := *frames[p].Dec; got != want {
			t.Errorf("%s: %v, want %v", filepath.Base(p), got, want)
		}
	}
}

func TestAutoAnalysisToggle(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	if s := a.GetAutoAnalysisStatus(); !s.Enabled || s.Phase != AutoPhaseIdle {
		t.Errorf("default status = %+v, want enabled and idle", s)
	}
	must(t, a.SetAutoAnalysis(false))
	if a.GetAutoAnalysisStatus().Enabled {
		t.Error("still enabled after turning it off")
	}
	must(t, a.SetAutoAnalysis(true))
	if !a.GetAutoAnalysisStatus().Enabled {
		t.Error("not enabled after turning it on")
	}
	a.autoAnalysis.wake() // no worker in tests: must not block
}
