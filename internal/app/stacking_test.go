package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// writeStackFITS writes a tiny FITS stack with the given STACKCNT.
func writeStackFITS(t *testing.T, path string, stackCount int) {
	t.Helper()
	var hdr []byte
	card := func(s string) { hdr = append(hdr, fmt.Sprintf("%-80s", s)...) }
	card(fmt.Sprintf("%-8s= %20s", "SIMPLE", "T"))
	card(fmt.Sprintf("%-8s= %20d", "BITPIX", 16))
	card(fmt.Sprintf("%-8s= %20d", "NAXIS", 2))
	card(fmt.Sprintf("%-8s= %20d", "NAXIS1", 1))
	card(fmt.Sprintf("%-8s= %20d", "NAXIS2", 1))
	card(fmt.Sprintf("%-8s= %20d", "STACKCNT", stackCount))
	card(fmt.Sprintf("%-8s= %20s", "LIVETIME", fmt.Sprintf("%d.", stackCount*20)))
	card("END")
	for len(hdr)%2880 != 0 {
		hdr = append(hdr, ' ')
	}
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, append(hdr, make([]byte, 2880)...), 0o644))
}

func TestGetStackingOptions(t *testing.T) {
	a := newTestApp(t)
	root := t.TempDir()
	must(t, a.store().Set(store.KeyRootFolder, root))
	std, _ := a.store().CreateProject("s", "", "/p/s", store.ProjectKindStandard)
	nightly, _ := a.store().CreateProject("n", "", "/p/n", store.ProjectKindNightly)

	// Without eirin-stack a new project starts on Siril.
	t.Setenv("PATH", t.TempDir())
	o, err := a.GetStackingOptions("/p/s")
	if err != nil {
		t.Fatal(err)
	}
	if o.Native() {
		t.Errorf("no stacker: engine = %q", o.Engine)
	}
	exe := filepath.Join(t.TempDir(), "eirin-stack")
	must(t, os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755))
	must(t, a.store().Set(store.KeyNativeStackerPath, exe))
	if o, _ = a.GetStackingOptions("/p/s"); o != stacking.DefaultOptions() {
		t.Errorf("standard defaults = %+v", o)
	}
	o, _ = a.GetStackingOptions("/p/n")
	if o.Destination != filepath.Join(root, "individual_stacks") {
		t.Errorf("nightly destination = %q", o.Destination)
	}
	must(t, a.store().SetProjectStackOptions(std.ID, `{"filterFrames":false,"weighting":"wfwhm","featherAmount":50,"cleanUp":true}`))
	o, _ = a.GetStackingOptions("/p/s")
	if o.FilterFrames || o.Weighting != "wfwhm" || o.FeatherAmount != 50 {
		t.Errorf("remembered = %+v", o)
	}
	must(t, a.store().SetProjectStackOptions(std.ID, `{"engine":"siril","filterRoundness":97}`))
	if o, _ = a.GetStackingOptions("/p/s"); o.Native() || o.FilterRoundness != 97 {
		t.Errorf("a project keeps the engine and filters it was stacked with: %+v", o)
	}
	must(t, a.store().SetProjectStackOptions(nightly.ID, `not json`))
	if o, _ = a.GetStackingOptions("/p/n"); !o.FilterFrames {
		t.Errorf("bad JSON should fall back to defaults: %+v", o)
	}
	if _, err := a.GetStackingOptions("/nope"); err == nil {
		t.Error("unknown project should fail")
	}
}

func TestGetStackPlan(t *testing.T) {
	a := newTestApp(t)
	proj, nas := t.TempDir(), t.TempDir()
	for _, n := range []string{"l1.fit", "l2.fit", "l3.fit"} {
		writeTestFile(t, filepath.Join(proj, "lights", n), "x")
	}
	big := filepath.Join(nas, "big_night.fit")
	small := filepath.Join(nas, "small_night.fit")
	writeStackFITS(t, big, 100)
	writeStackFITS(t, small, 10)
	for _, s := range []string{big, small} {
		must(t, os.MkdirAll(filepath.Join(proj, "stacks"), 0o755))
		must(t, os.Symlink(s, filepath.Join(proj, "stacks", filepath.Base(s))))
	}
	must(t, os.Symlink(filepath.Join(nas, "gone.fit"), filepath.Join(proj, "stacks", "gone.fit")))

	plan, err := a.GetStackPlan(proj)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Lights != 3 || len(plan.Stacks) != 3 {
		t.Fatalf("plan = %+v", plan)
	}
	got := map[string]StackInput{}
	for _, s := range plan.Stacks {
		got[s.Name] = s
	}
	if got["big_night.fit"].StackCount != 100 || got["small_night.fit"].StackCount != 10 || got["big_night.fit"].Livetime != 2000 {
		t.Errorf("weights = %+v", plan.Stacks)
	}
	if !got["gone.fit"].Missing {
		t.Errorf("gone.fit should be missing: %+v", got["gone.fit"])
	}
}

func TestCountMissing(t *testing.T) {
	dir := t.TempDir()
	here := filepath.Join(dir, "a.fit")
	must(t, os.WriteFile(here, []byte("a"), 0o644))
	link := filepath.Join(dir, "link.fit")
	must(t, os.Symlink(here, link))
	dangling := filepath.Join(dir, "dangling.fit")
	must(t, os.Symlink(filepath.Join(dir, "nope"), dangling))
	paths := []string{here, link, dangling, filepath.Join(dir, "gone.fit"), filepath.Join(dir, "no", "dir.fit")}
	if n := countMissing(paths); n != 3 {
		t.Errorf("countMissing = %d, want 3", n)
	}
}
