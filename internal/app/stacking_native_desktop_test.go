//go:build !server

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hawawa4/eirin/internal/nativestack"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// testRun is a stackRun over a fake stacker, recording the lines shown.
func testRun(a *App, r nativestack.Runner, lines *[]string) *stackRun {
	rec := func(s string) { *lines = append(*lines, s) }
	return &stackRun{a: a, native: r, hooks: stacking.Hooks{Step: rec, Line: rec, Warn: rec, Progress: rec}}
}

// fakeStacker writes the outputs a job asks for, as eirin-stack would.
type fakeStacker struct {
	t    *testing.T
	spec nativestack.Spec
}

func (f *fakeStacker) Run(_ context.Context, spec nativestack.Spec, on func(nativestack.Event)) error {
	f.spec = spec
	cards := []string{
		"OBJECT  = 'M 42    '",
		"DATE-OBS= '2026-12-01T22:00:00'",
		"STACKCNT=                    2",
		"FILTER  = 'LP      '",
	}
	on(nativestack.Event{Event: "frames", Frames: []nativestack.Frame{
		{File: spec.Subs[0], Registered: true, Kept: true},
		{File: spec.Subs[1], Registered: true, Kept: true},
		{File: spec.Subs[2], Registered: true, Reasons: []string{"fwhm"}},
	}})
	for kind, p := range map[string]string{"stack": spec.Outputs.Stack, "bge": spec.Outputs.BGE, "color": spec.Outputs.Color} {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			f.t.Errorf("%s exists: the stacker never overwrites", p)
		}
		writeHeaderFITS(f.t, p, 10, 10, cards...)
		on(nativestack.Event{Event: "output", Kind: kind, Path: p, StackCnt: 2})
	}
	ok := true
	on(nativestack.Event{Event: "done", OK: &ok})
	return nil
}

func TestStackProjectNative(t *testing.T) {
	a := newTestApp(t)
	folder := lightsAt(t, a, [][2]float64{{83.8, -5.4}, {83.81, -5.39}, {83.79, -5.41}, {83.8, -5.38}})
	workDir := filepath.Join(folder, ".eirin")
	writeHeaderFITS(t, filepath.Join(workDir, nativeStackName), 1, 1) // a previous run's
	fake := &fakeStacker{t: t}
	var lines []string
	run := testRun(a, fake, &lines)

	o := stacking.DefaultOptions()
	o.Engine, o.BackgroundExtraction, o.SPCC, o.SPCCFilter = stacking.EngineNative, true, true, stacking.SPCCFilterAuto
	plan := StackPlan{Lights: 4, Telescope: "S50 Pro", Filter: "LP"}
	outputs, count, err := a.stackProjectNative(context.Background(), run, folder, workDir, plan, o)
	must(t, err)
	if count != 2 || len(outputs) != 3 {
		t.Fatalf("outputs %v, count %d", outputs, count)
	}
	for i, suffix := range []string{".fit", "_bge.fit", "_spcc.fit"} {
		if filepath.Dir(outputs[i]) != folder || !strings.HasSuffix(outputs[i], "_stack"+suffix) {
			t.Errorf("output %d = %s", i, outputs[i])
		}
		if _, err := os.Stat(outputs[i]); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(workDir, nativeStackName)); err == nil {
		t.Error("the work copy should have moved")
	}
	if all := strings.Join(lines, "\n"); !strings.Contains(all, "Framing: min (4 subs") || !strings.Contains(all, "Kept 2 of 3 subs; left out: 1 blurry (FWHM).") {
		t.Errorf("lines:\n%s", all)
	}
	s := fake.spec
	if len(s.Subs) != 4 || s.Stack.Framing != nativestack.FramingMin || !s.BGE.Enabled || !s.Color.Enabled ||
		s.Color.Sensor != stacking.SPCCSensor("S50 Pro") || s.Color.Filter != stacking.SPCCFilterName(stacking.SPCCFilterAuto, "LP") ||
		s.WorkDir != filepath.Join(workDir, nativeWorkSub) || len(s.Keywords) != 1 || s.Keywords[0].Key != stacking.KeyStackKind {
		t.Errorf("spec = %+v", s)
	}

	// Again: new names, nothing overwritten. Unknown scope (not in the
	// library, and the subs' headers don't say): no SPCC.
	plan.Telescope = ""
	again, _, err := a.stackProjectNative(context.Background(), run, folder, workDir, plan, o)
	must(t, err)
	if len(again) != 2 || again[0] == outputs[0] || fake.spec.Color.Enabled || fake.spec.Outputs.Color != "" {
		t.Errorf("second run: %v, spec %+v", again, fake.spec.Color)
	}
}

func TestScopeOfSubs(t *testing.T) {
	sub := filepath.Join(t.TempDir(), "Light_1.fit")
	writeHeaderFITS(t, sub, 10, 10, "TELESCOP= 'S50 Pro_8dc7900b'", "CREATOR = 'ZWO Seestar S50 Pro'", "FILTER  = 'LP      '")
	if m, f := scopeOfSubs(StackPlan{}, []string{sub}); m != "S50 Pro" || f != "LP" {
		t.Errorf("from the header: %q %q", m, f)
	}
	if m, f := scopeOfSubs(StackPlan{Telescope: "S30", Filter: "IRCUT"}, []string{sub}); m != "S30" || f != "IRCUT" {
		t.Errorf("the library wins: %q %q", m, f)
	}
	if m, f := scopeOfSubs(StackPlan{}, nil); m != "" || f != "" {
		t.Errorf("no subs: %q %q", m, f)
	}
}

func TestStackNightNative(t *testing.T) {
	a := newTestApp(t)
	lights, workDir := t.TempDir(), filepath.Join(t.TempDir(), ".eirin")
	for _, n := range []string{"a.fit", "b.fit", "c.fits", "notes.txt"} {
		writeTestFile(t, filepath.Join(lights, n), "x")
	}
	fake := &fakeStacker{t: t}
	var lines []string
	run := testRun(a, fake, &lines)
	o := stacking.DefaultOptions().ForNight()
	o.Engine = stacking.EngineNative
	keys := []stacking.Keyword{{Key: stacking.KeyNight, Value: "2026-12-01"}}
	local, info, stem, err := a.stackNightNative(context.Background(), run, lights, workDir, "2026-12-01", keys, o)
	must(t, err)
	if info.StackCount != 2 || filepath.Dir(local) != workDir || filepath.Base(local) != stem+".fit" || !strings.Contains(stem, "2026-12-01") {
		t.Errorf("local %s, stem %s, info %+v", local, stem, info)
	}
	s := fake.spec
	if len(s.Subs) != 3 || s.Stack.Framing != nativestack.FramingMax || s.BGE.Enabled || s.Color.Enabled || s.Keywords[0].Value != "2026-12-01" {
		t.Errorf("spec = %+v", s)
	}
}

// TestStartProjectStackNativeReal stacks a real project with the real
// eirin-stack through StartProjectStack: the background job, its status and
// the saved files. Opt-in, like stacking.TestStackLightsNativeReal (same
// variables; `just test-stacker-e2e` runs both).
func TestStartProjectStackNativeReal(t *testing.T) {
	exe, dir := os.Getenv("EIRIN_STACK_E2E_EXE"), os.Getenv("EIRIN_STACK_E2E_SUBS")
	if exe == "" || dir == "" {
		t.Skip("set EIRIN_STACK_E2E_EXE and EIRIN_STACK_E2E_SUBS to run")
	}
	a := newTestApp(t)
	must(t, a.store().Set(store.KeyProjectsFolder, t.TempDir()))
	must(t, a.SetNativeStackerPath(exe))
	p, err := a.CreateProject("e2e", "", "")
	must(t, err)
	subs := stacking.ListFITS(dir)
	if len(subs) > 12 {
		subs = subs[:12]
	}
	for _, s := range subs {
		must(t, os.Symlink(s, filepath.Join(p.Folder, "lights", filepath.Base(s))))
	}
	t.Setenv("PATH", t.TempDir()) // no Siril: the native engine mustn't need it

	o, err := a.GetStackingOptions(p.Folder)
	must(t, err)
	o.Engine, o.BackgroundExtraction, o.SPCC = stacking.EngineNative, true, true
	must(t, a.StartProjectStack(p.Folder, o))
	deadline := time.Now().Add(3 * time.Minute)
	var s StackingStatus
	for {
		s = a.GetStackingStatus()
		if s.Phase != StackPhaseRunning || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("phase %s, step %q\n%s", s.Phase, s.Step, strings.Join(s.Log, "\n"))
	if s.Phase != StackPhaseDone || len(s.Results) != 1 || !s.Results[0].OK {
		t.Fatalf("status = %+v", s)
	}
	r := s.Results[0]
	if len(r.Outputs) != 3 || r.StackCount < 2 {
		t.Fatalf("result = %+v", r)
	}
	for _, out := range r.Outputs {
		if filepath.Dir(out) != p.Folder {
			t.Errorf("%s isn't in the project folder", out)
		}
		info, err := stacking.ReadStackInfo(out)
		if err != nil || info.StackCount != r.StackCount {
			t.Errorf("%s: %+v, %v", out, info, err)
		}
	}
	if _, err := os.Stat(filepath.Join(p.Folder, ".eirin", stackLogName)); err != nil {
		t.Error(err)
	}
}
