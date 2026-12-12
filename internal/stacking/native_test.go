package stacking

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hawawa4/eirin/internal/nativestack"
)

func TestNativeSpecMapsTheOptions(t *testing.T) {
	o := DefaultOptions()
	o.Engine = EngineNative
	o.BGESmoothing = 0.2
	job := NativeJob{
		Subs: []string{"/p/lights/a.fit", "/p/lights/b.fit"}, WorkDir: "/p/.eirin/native",
		Framing: nativestack.FramingMin, BGE: true, SPCC: true,
		Sensor: "ZWO Seestar S50 Pro", Filter: "ZWO Seestar LP",
		Outputs: nativestack.Outputs{Stack: "/w/s.fit", BGE: "/w/b.fit", Color: "/w/c.fit"},
		Keys:    []Keyword{{Key: KeyStackKind, Value: "stack", Comment: "Stacked by Eirin"}},
	}
	s := NativeSpec(o, job)
	if s.Version != nativestack.SpecVersion || s.WorkDir != job.WorkDir || len(s.Subs) != 2 {
		t.Fatalf("spec = %+v", s)
	}
	if s.Stack.Keep != (nativestack.Keep{FWHM: 97, Round: 97, Bkg: 97, Stars: 100}) || s.Stack.Weighting != "noise" {
		t.Errorf("stack = %+v", s.Stack)
	}
	if s.Stack.Feather != nil || s.Stack.Framing != "min" || s.Stack.Drizzle != 1 {
		t.Errorf("framing = %+v", s.Stack)
	}
	if !s.BGE.Enabled || s.BGE.Smoothing != 0.2 || !s.Color.Enabled || s.Color.Sensor != job.Sensor || s.Color.Filter != job.Filter {
		t.Errorf("bge/color = %+v %+v", s.BGE, s.Color)
	}
	if s.Outputs != job.Outputs || len(s.Keywords) != 1 || s.Keywords[0].Value != "stack" {
		t.Errorf("outputs/keys = %+v %+v", s.Outputs, s.Keywords)
	}

	o.FilterFrames, o.Weighting, o.Feather, o.FeatherAmount = false, WeightNone, true, 40
	job.BGE, job.SPCC = false, false
	s = NativeSpec(o, job)
	if s.Stack.Keep != (nativestack.Keep{FWHM: 100, Round: 100, Bkg: 100, Stars: 100}) || s.Stack.Weighting != "none" {
		t.Errorf("no filters/weights = %+v", s.Stack)
	}
	if s.Stack.Feather == nil || *s.Stack.Feather != 40 {
		t.Errorf("feather = %v", s.Stack.Feather)
	}
	if s.BGE.Enabled || s.Color.Enabled || s.Outputs.BGE != "" || s.Outputs.Color != "" {
		t.Errorf("disabled steps still have outputs: %+v", s)
	}
}

// fakeNative replays events, as the stacker would print them.
type fakeNative struct {
	events []nativestack.Event
	err    error
	spec   nativestack.Spec
}

func (f *fakeNative) Run(_ context.Context, spec nativestack.Spec, on func(nativestack.Event)) error {
	f.spec = spec
	for _, e := range f.events {
		on(e)
	}
	return f.err
}

func ip(v int) *int { return &v }

func TestStackLightsNative(t *testing.T) {
	fr := []nativestack.Frame{
		{File: "a", Registered: true, Kept: true},
		{File: "b", Registered: true, Kept: true},
		{File: "c", Registered: true, Reasons: []string{"fwhm", "background"}},
		{File: "d", Reasons: []string{"registration"}},
		{File: "e", Registered: true, Reasons: []string{"fwhm"}},
	}
	f := &fakeNative{events: []nativestack.Event{
		{Event: "start"},
		{Event: "framing", Mode: "min", Detail: "1 pointing"},
		{Event: "step", Step: "analyze", Label: "Measuring frames", Done: ip(0), Total: ip(5)},
		{Event: "step", Step: "analyze", Label: "Measuring frames", Done: ip(3), Total: ip(5)},
		{Event: "log", Msg: "pass 1: 1s"},
		{Event: "step", Step: "register", Label: "Registering frames"},
		{Event: "frames", Kept: 2, Registered: 4, Backend: "wgpu Vulkan (GPU)", Frames: fr},
		{Event: "output", Kind: "stack", Path: "/w/s.fit", StackCnt: 2},
		{Event: "step", Step: "bge", Label: "Extracting the background"},
		{Event: "warning", Step: "bge", Msg: "background extraction failed: offline"},
		{Event: "step", Step: "color", Label: "Colour calibration (SPCC)"},
		{Event: "output", Kind: "color", Path: "/w/c.fit", StackCnt: 2},
		{Event: "done"},
	}}
	var steps, progress, lines, warns []string
	h := Hooks{
		Step:     func(s string) { steps = append(steps, s) },
		Progress: func(s string) { progress = append(progress, s) },
		Line:     func(s string) { lines = append(lines, s) },
		Warn:     func(s string) { warns = append(warns, s) },
	}
	job := NativeJob{Subs: []string{"a", "b", "c", "d", "e"}, WorkDir: "/w", Framing: "min", BGE: true, SPCC: true,
		Sensor: "S", Filter: "F", Outputs: nativestack.Outputs{Stack: "/w/s.fit", BGE: "/w/b.fit", Color: "/w/c.fit"}}
	res, err := StackLightsNative(context.Background(), f, h, job, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if res.Stack != "/w/s.fit" || res.BGE != "" || res.Color != "/w/c.fit" || res.StackCount != 2 || res.Total != 5 || len(res.Frames) != 5 {
		t.Errorf("result = %+v", res)
	}
	if strings.Join(steps, "|") != "Measuring frames|Registering frames|Background extraction|Colour calibration (SPCC)" {
		t.Errorf("steps = %q", steps)
	}
	if len(progress) != 2 || progress[1] != "Measuring frames — 3 of 5" {
		t.Errorf("progress = %q", progress)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "offline") {
		t.Errorf("warnings = %q", warns)
	}
	all := strings.Join(lines, "\n")
	if !strings.Contains(all, "Framing: min (1 pointing)") ||
		!strings.Contains(all, "Kept 2 of 5 subs; left out: 2 blurry (FWHM), 1 bright background, 1 didn't register (wgpu Vulkan (GPU)).") {
		t.Errorf("lines = %s", all)
	}
	if f.spec.Outputs.BGE != "/w/b.fit" || f.spec.Color.Sensor != "S" {
		t.Errorf("spec = %+v", f.spec)
	}
}

func TestStackLightsNativeErrors(t *testing.T) {
	job := NativeJob{Subs: []string{"a"}, Outputs: nativestack.Outputs{Stack: "/w/s.fit"}}
	if _, err := StackLightsNative(context.Background(), &fakeNative{}, Hooks{}, job, DefaultOptions()); err == nil {
		t.Error("one sub stacked")
	}
	job.Subs = []string{"a", "b"}
	boom := &nativestack.JobError{Step: "stack", Msg: "no frames could be registered"}
	_, err := StackLightsNative(context.Background(), &fakeNative{err: boom}, Hooks{}, job, DefaultOptions())
	if !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
	_, err = StackLightsNative(context.Background(), &fakeNative{events: []nativestack.Event{{Event: "done"}}}, Hooks{}, job, DefaultOptions())
	if err == nil || !strings.Contains(err.Error(), "no stack") {
		t.Errorf("err = %v", err)
	}
}

// TestStackLightsNativeReal runs the real eirin-stack on real subs, to check
// the Go and Rust sides of the job contract agree. Opt-in:
//
//	EIRIN_STACK_E2E_EXE=stacker/target/release/eirin-stack \
//	EIRIN_STACK_E2E_SUBS=/path/to/seestar/lights just test
//
// The first 12 subs are stacked, with background extraction and SPCC for an
// S50 Pro with the LP filter.
func TestStackLightsNativeReal(t *testing.T) {
	exe, dir := os.Getenv("EIRIN_STACK_E2E_EXE"), os.Getenv("EIRIN_STACK_E2E_SUBS")
	if exe == "" || dir == "" {
		t.Skip("set EIRIN_STACK_E2E_EXE and EIRIN_STACK_E2E_SUBS to run")
	}
	subs := ListFITS(dir)
	if len(subs) > 12 {
		subs = subs[:12]
	}
	work := t.TempDir()
	var lines []string
	h := Hooks{
		Step:     func(s string) { lines = append(lines, "step: "+s) },
		Line:     func(s string) { lines = append(lines, s) },
		Warn:     func(s string) { lines = append(lines, "warning: "+s) },
		Progress: func(string) {},
	}
	r := nativestack.ExecRunner{Exe: exe, Raw: func(string) {}}
	o := DefaultOptions()
	o.Engine = EngineNative
	job := NativeJob{
		Subs: subs, WorkDir: filepath.Join(work, "native"), Framing: nativestack.FramingAuto,
		BGE: true, SPCC: true, Sensor: SPCCSensor("S50 Pro"), Filter: SPCCFilterName(SPCCFilterAuto, "LP"),
		Outputs: nativestack.Outputs{
			Stack: filepath.Join(work, "s.fit"), BGE: filepath.Join(work, "b.fit"), Color: filepath.Join(work, "c.fit"),
		},
		Keys: []Keyword{{Key: KeyStackKind, Value: "stack", Comment: "Stacked by Eirin"}},
	}
	res, err := StackLightsNative(context.Background(), r, h, job, o)
	t.Log(strings.Join(lines, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := ReadStackInfo(res.Stack)
	if err != nil {
		t.Fatal(err)
	}
	if info.StackCount != res.StackCount || info.StackCount < 2 || len(res.Frames) != len(subs) {
		t.Errorf("info %+v, result %+v", info, res)
	}
	for _, p := range []string{res.BGE, res.Color} {
		if p == "" {
			t.Error("missing a BGE or SPCC output")
		} else if _, err := ReadStackInfo(p); err != nil {
			t.Error(err)
		}
	}
}
