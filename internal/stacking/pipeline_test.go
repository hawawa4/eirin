package stacking

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fakeRunner simulates Siril: it records every command and creates the files
// each command would, in the folder the script cd'd into.
type fakeRunner struct {
	cmds          []string
	failSolve     bool                   // seqplatesolve runs but solves nothing
	failCommand   string                 // a command prefix whose script fails
	stars         func(image int) string // what findstar lists; link copies the files then
	cancelOnStack context.CancelFunc
}

var (
	outRe  = regexp.MustCompile(`-out=([^ "]+)`)
	quoted = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
)

func unq(s string) string {
	if m := quoted.FindStringSubmatch(s); m != nil {
		return strings.ReplaceAll(m[1], `\"`, `"`)
	}
	return s
}

func touch(t interface{ Helper() }, p string) {
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte("x"), 0o644)
}

func (f *fakeRunner) Run(ctx context.Context, cmds []string, line func(string)) (bool, []string, error) {
	cwd, image := "", 0
	for _, c := range cmds {
		f.cmds = append(f.cmds, c)
		if f.failCommand != "" && strings.HasPrefix(c, f.failCommand) {
			return false, []string{"Error: something broke in " + f.failCommand}, nil
		}
		fields := strings.Fields(c)
		switch fields[0] {
		case "cd":
			cwd = unq(c)
		case "link":
			out := strings.TrimPrefix(unq(c), "-out=")
			// Like Siril: one link per FITS file of cwd, and no .seq.
			for i := 1; i <= CountFITS(cwd); i++ {
				p := filepath.Join(out, fmt.Sprintf("%s_%05d.fit", fields[1], i))
				touch(nil, p)
				if f.stars != nil {
					b, _ := os.ReadFile(filepath.Join(cwd, fmt.Sprintf("stack_%03d.fit", i)))
					_ = os.WriteFile(p, b, 0o644)
				}
			}
		case "load":
			fmt.Sscanf(fields[1][strings.LastIndex(fields[1], "_")+1:], "%d", &image)
		case "findstar":
			if f.stars != nil {
				_ = os.WriteFile(strings.TrimPrefix(unq(c), "-out="), []byte(f.stars(image)), 0o644)
			}
		case "calibrate":
			// The calibrated frames and their sequence.
			entries, _ := os.ReadDir(cwd)
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), fields[1]) && IsFITSName(e.Name()) {
					touch(nil, filepath.Join(cwd, "pp_"+e.Name()))
				}
			}
			touch(nil, filepath.Join(cwd, "pp_"+fields[1]+".seq"))
		case "seqsubsky":
			touch(nil, filepath.Join(cwd, "bkg_"+fields[1]+".seq"))
		case "seqplatesolve":
			if !f.failSolve {
				line("Astrometric registration computed.")
			}
		case "seqapplyreg":
			touch(nil, filepath.Join(cwd, "r_"+fields[1]+".seq"))
		case "stack":
			if f.cancelOnStack != nil {
				f.cancelOnStack()
				return false, nil, context.Canceled
			}
			m := outRe.FindStringSubmatch(c)
			touch(nil, filepath.Join(cwd, m[1]+".fit"))
		case "save":
			name := strings.Trim(strings.TrimPrefix(c, "save "), `"`)
			if !filepath.IsAbs(name) {
				name = filepath.Join(cwd, name)
			}
			if _, err := os.Stat(name + ".fit"); err != nil {
				touch(nil, name+".fit")
			}
		}
	}
	line(successMarker)
	return true, nil, nil
}

func (f *fakeRunner) has(prefix string) bool {
	for _, c := range f.cmds {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func (f *fakeRunner) find(prefix string) string {
	for _, c := range f.cmds {
		if strings.HasPrefix(c, prefix) {
			return c
		}
	}
	return ""
}

func makeLights(t *testing.T, n int) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "lights")
	for i := 0; i < n; i++ {
		touch(nil, filepath.Join(dir, "Light_"+string(rune('a'+i))+".fit"))
	}
	return dir
}

func TestStackLightsCommandSequence(t *testing.T) {
	lights := makeLights(t, 3)
	work := filepath.Join(t.TempDir(), ".eirin")
	r := &fakeRunner{}
	var steps []string
	out, err := StackLights(context.Background(), r, nil, Hooks{Step: func(s string) { steps = append(steps, s) }}, lights, work, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(work, "process", lightsStackName+".fit"); out != want {
		t.Errorf("result = %s, want %s", out, want)
	}
	wantOrder := []string{"link lights", "calibrate lights_ -cfa -equalize_cfa -debayer", "seqplatesolve pp_lights_", "seqapplyreg pp_lights_ -framing=max", "stack r_pp_lights_ rej 3 3"}
	i := 0
	for _, c := range r.cmds {
		if i < len(wantOrder) && strings.HasPrefix(c, wantOrder[i]) {
			i++
		}
	}
	if i != len(wantOrder) {
		t.Errorf("commands out of order or missing (matched %d/%d):\n%s", i, len(wantOrder), strings.Join(r.cmds, "\n"))
	}
	if r.has("register") || r.has("seqsubsky") {
		t.Errorf("unexpected fallback/background step:\n%s", strings.Join(r.cmds, "\n"))
	}
	stack := r.find("stack ")
	for _, want := range []string{"-weight=noise", "-32b", "-maximize", "-filter-included"} {
		if !strings.Contains(stack, want) {
			t.Errorf("stack command %q lacks %s", stack, want)
		}
	}
	if strings.Contains(stack, "-feather") {
		t.Errorf("feathering is off by default: %q", stack)
	}
	if apply := r.find("seqapplyreg"); !strings.Contains(apply, "-filter-round=98%") || !strings.Contains(apply, "-filter-wfwhm=99%") || !strings.Contains(apply, "-filter-bkg=99%") || !strings.Contains(apply, "-filter-nbstars=99%") {
		t.Errorf("filters: %q", apply)
	}
	if args := FilterArgs(Options{FilterFrames: true, FilterRoundness: 98, FilterWFWHM: 100, FilterBackground: 100, FilterStarCount: 100}); len(args) != 1 {
		t.Errorf("a filter at 100%% is left out: %q", args)
	}
	if len(steps) == 0 || !strings.HasPrefix(steps[0], "Linking 3 lights") {
		t.Errorf("steps = %v", steps)
	}
}

func TestStackLightsOptions(t *testing.T) {
	lights := makeLights(t, 2)
	o := DefaultOptions()
	o.BackgroundExtraction = true
	o.RestrictFraming = true
	o.Feather = true
	o.FeatherAmount = 40
	o.Weighting = WeightNone
	o.FilterFrames = false
	r := &fakeRunner{}
	if _, err := StackLights(context.Background(), r, nil, Hooks{}, lights, t.TempDir(), o); err != nil {
		t.Fatal(err)
	}
	if !r.has("seqsubsky pp_lights_ 1") || !r.has("seqplatesolve bkg_pp_lights_") {
		t.Errorf("background extraction not chained:\n%s", strings.Join(r.cmds, "\n"))
	}
	if apply := r.find("seqapplyreg"); apply != "seqapplyreg bkg_pp_lights_ -framing=current" {
		t.Errorf("apply = %q", apply)
	}
	stack := r.find("stack ")
	if !strings.Contains(stack, "-feather=40") || strings.Contains(stack, "-weight") {
		t.Errorf("stack = %q", stack)
	}
}

func TestStackLightsFallsBackToStarAlignment(t *testing.T) {
	r := &fakeRunner{failSolve: true}
	var warned []string
	if _, err := StackLights(context.Background(), r, nil, Hooks{Warn: func(s string) { warned = append(warned, s) }}, makeLights(t, 2), t.TempDir(), DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	if !r.has("register pp_lights_ -2pass") {
		t.Errorf("no star-alignment fallback:\n%s", strings.Join(r.cmds, "\n"))
	}
	if len(warned) != 1 {
		t.Errorf("warnings = %v", warned)
	}
}

func TestStackLightsFailingStep(t *testing.T) {
	r := &fakeRunner{failCommand: "calibrate"}
	_, err := StackLights(context.Background(), r, nil, Hooks{}, makeLights(t, 2), t.TempDir(), DefaultOptions())
	var se *StepError
	if !errors.As(err, &se) || se.Step != "Debayering" || !strings.Contains(err.Error(), "something broke") {
		t.Fatalf("err = %v", err)
	}
}

func TestStackLightsNeedsTwoFrames(t *testing.T) {
	if _, err := StackLights(context.Background(), &fakeRunner{}, nil, Hooks{}, makeLights(t, 1), t.TempDir(), DefaultOptions()); err == nil {
		t.Fatal("want error for a single frame")
	}
}

func TestStackLightsCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &fakeRunner{cancelOnStack: cancel}
	_, err := StackLights(ctx, r, nil, Hooks{}, makeLights(t, 2), t.TempDir(), DefaultOptions())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestStackLightsCleanUp(t *testing.T) {
	work := t.TempDir()
	o := DefaultOptions()
	o.CleanUp = true
	if _, err := StackLights(context.Background(), &fakeRunner{}, nil, Hooks{}, makeLights(t, 2), work, o); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(work, "process"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 1 || names[0] != lightsStackName+".fit" {
		t.Errorf("work folder after clean-up = %v", names)
	}
}

func TestMergeStacksWeightsBySubCount(t *testing.T) {
	src := t.TempDir()
	a := filepath.Join(src, "a.fit")
	b := filepath.Join(src, "b.fits")
	touch(nil, a)
	touch(nil, b)
	work := t.TempDir()
	r := &fakeRunner{}
	o := DefaultOptions()
	o.Weighting = WeightNbStars // anything but noise
	out, err := MergeStacks(context.Background(), r, nil, Hooks{}, []string{b, a}, work, o)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(work, "merge", mergeStackName+".fit"); out != want {
		t.Errorf("out = %s", out)
	}
	// Inputs are copied (plate solving writes into them), never used in place.
	for _, n := range []string{"stack_001.fit", "stack_002.fits"} {
		if _, err := os.Stat(filepath.Join(work, "merge-in", n)); err != nil {
			t.Errorf("missing copy %s", n)
		}
	}
	if link := r.find("cd "); !strings.Contains(link, "merge-in") {
		t.Errorf("link should run on the copies: %q", link)
	}
	// Each is solved alone, and seqplatesolve only reads the solutions.
	if n := strings.Count(strings.Join(r.cmds, "\n"), "\nplatesolve -force"); n != 2 || strings.Contains(r.find("seqplatesolve"), "-force") {
		t.Errorf("solving: %q", r.cmds)
	}
	merge := r.find("stack ")
	for _, want := range []string{"rej none", "-norm=addscale", "-weight=nbstack", "-overlap_norm", "-maximize", "-out=merged"} {
		if !strings.Contains(merge, want) {
			t.Errorf("merge %q lacks %s", merge, want)
		}
	}
	if apply := r.find("seqapplyreg"); strings.Contains(apply, "-filter") {
		t.Errorf("no frame filters when merging: %q", apply)
	}
}

func TestMergeStacksSingleInput(t *testing.T) {
	src := filepath.Join(t.TempDir(), "only.fit")
	touch(nil, src)
	r := &fakeRunner{}
	out, err := MergeStacks(context.Background(), r, nil, Hooks{}, []string{src}, t.TempDir(), DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if out == src || filepath.Base(out) != "stack_001.fit" || len(r.cmds) != 0 {
		t.Errorf("out = %s, cmds = %v", out, r.cmds)
	}
}

func TestSaveStackAndSPCC(t *testing.T) {
	dir := t.TempDir()
	r := &fakeRunner{}
	saved, err := SaveStack(context.Background(), r, Hooks{}, "/w/merged.fit", filepath.Join(dir, "M_31_stack"),
		[]Keyword{{Key: KeyStackKind, Value: "night", Comment: "Eirin per-night stack"}})
	if err != nil {
		t.Fatal(err)
	}
	if saved != filepath.Join(dir, "M_31_stack.fit") {
		t.Errorf("saved = %s", saved)
	}
	if !r.has(`update_key EIRINSTK "night" "Eirin per-night stack"`) {
		t.Errorf("cmds = %v", r.cmds)
	}
	spcc, err := ApplySPCC(context.Background(), r, Hooks{}, saved, filepath.Join(dir, "M_31_stack_spcc"), "ZWO Seestar S50", "UV/IR Block")
	if err != nil || filepath.Base(spcc) != "M_31_stack_spcc.fit" {
		t.Fatalf("spcc = %s, %v", spcc, err)
	}
	if c := r.find("spcc "); c != `spcc "-oscsensor=ZWO Seestar S50" "-oscfilter=UV/IR Block" "-whiteref=Average Spiral Galaxy"` {
		t.Errorf("spcc = %q", c)
	}
}

func TestUniqueStem(t *testing.T) {
	dir := t.TempDir()
	if got := UniqueStem(dir, "a"); got != filepath.Join(dir, "a") {
		t.Errorf("got %s", got)
	}
	touch(nil, filepath.Join(dir, "a.fit"))
	touch(nil, filepath.Join(dir, "a_2.fits"))
	if got := UniqueStem(dir, "a"); got != filepath.Join(dir, "a_3") {
		t.Errorf("got %s", got)
	}
}

func TestStepErrorMessage(t *testing.T) {
	e := &StepError{Step: "Stacking", Tail: []string{"Running command: stack", "Not enough images to stack", "Setting CWD (Current Working Directory) to '/home'"}}
	if got := e.Error(); got != "Stacking failed in Siril: Not enough images to stack" {
		t.Errorf("got %q", got)
	}
}

// fakeExtractor simulates GraXpert: it writes <outStem>.fits holding the
// input's content plus a "+" per pass, so tests see how often it ran.
type fakeExtractor struct {
	calls     []string // the input of every call
	smoothing []float64
	failOn    string // fail when the input's base name contains this
	cancel    context.CancelFunc
}

func (f *fakeExtractor) Extract(ctx context.Context, in, outStem string, smoothing float64) ([]string, error) {
	f.calls = append(f.calls, in)
	f.smoothing = append(f.smoothing, smoothing)
	if f.cancel != nil {
		f.cancel()
		return nil, context.Canceled
	}
	if f.failOn != "" && strings.Contains(filepath.Base(in), f.failOn) {
		return []string{"Error: model not found"}, errors.New("GraXpert failed: exit status 1")
	}
	b, err := os.ReadFile(in)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(outStem), 0o755); err != nil {
		return nil, err
	}
	return nil, os.WriteFile(outStem+".fits", append(b, '+'), 0o644)
}

func graxpertOptions() Options {
	o := DefaultOptions()
	o.BackgroundExtraction = true
	o.BackgroundMethod = BGEGraXpert
	o.CleanUp = false
	return o
}

func TestStackLightsGraXpert(t *testing.T) {
	work := t.TempDir()
	r := &fakeRunner{}
	gx := &fakeExtractor{}
	var steps []string
	h := Hooks{Step: func(s string) { steps = append(steps, s) }}
	if _, err := StackLights(context.Background(), r, gx, h, makeLights(t, 3), work, graxpertOptions()); err != nil {
		t.Fatal(err)
	}
	// 3 frames × 2 passes; Siril's own background extraction is not used.
	if len(gx.calls) != 6 || r.has("seqsubsky") {
		t.Fatalf("calls = %v, cmds:\n%s", gx.calls, strings.Join(r.cmds, "\n"))
	}
	for _, s := range gx.smoothing {
		if s != 0.7 {
			t.Errorf("smoothing = %v", s)
		}
	}
	// The second pass reads the first pass's result, not the original.
	if filepath.Base(gx.calls[0]) != "pp_lights_00001.fit" || !strings.Contains(gx.calls[1], "pass1.fits") {
		t.Errorf("passes aren't chained: %v", gx.calls[:2])
	}
	// The frames were corrected in place (two passes = two marks), so the
	// debayered sequence is what the next steps use.
	proc := filepath.Join(work, "process")
	for i := 1; i <= 3; i++ {
		b, err := os.ReadFile(filepath.Join(proc, fmt.Sprintf("pp_lights_%05d.fit", i)))
		if err != nil || string(b) != "x++" {
			t.Errorf("frame %d = %q, %v", i, b, err)
		}
	}
	if !r.has("seqplatesolve pp_lights_ ") || !r.has("seqapplyreg pp_lights_ ") {
		t.Errorf("later steps should use the debayered sequence:\n%s", strings.Join(r.cmds, "\n"))
	}
	if _, err := os.Stat(filepath.Join(proc, dirGraXpertWork)); !os.IsNotExist(err) {
		t.Error("GraXpert's scratch folder wasn't removed")
	}
	progress := 0
	for _, s := range steps {
		if strings.HasPrefix(s, "Background extraction (GraXpert): frame ") {
			progress++
		}
	}
	if progress != 3 {
		t.Errorf("progress steps = %v", steps)
	}
}

func TestStackLightsGraXpertPassesAndSmoothing(t *testing.T) {
	o := graxpertOptions()
	o.GraXpertPasses = 1
	o.GraXpertSmoothing = 0.35
	gx := &fakeExtractor{}
	if _, err := StackLights(context.Background(), &fakeRunner{}, gx, Hooks{}, makeLights(t, 2), t.TempDir(), o); err != nil {
		t.Fatal(err)
	}
	if len(gx.calls) != 2 || gx.smoothing[0] != 0.35 {
		t.Errorf("calls = %v, smoothing = %v", gx.calls, gx.smoothing)
	}
}

func TestStackLightsGraXpertFailure(t *testing.T) {
	gx := &fakeExtractor{failOn: "00002"}
	_, err := StackLights(context.Background(), &fakeRunner{}, gx, Hooks{}, makeLights(t, 3), t.TempDir(), graxpertOptions())
	var se *StepError
	if !errors.As(err, &se) || !strings.HasPrefix(se.Step, "Background extraction") || !strings.Contains(err.Error(), "model not found") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(strings.Join(se.Tail, "\n"), "pp_lights_00002.fit, pass 1") {
		t.Errorf("tail doesn't name the frame: %v", se.Tail)
	}
}

func TestStackLightsGraXpertNotSetUp(t *testing.T) {
	r := &fakeRunner{}
	_, err := StackLights(context.Background(), r, nil, Hooks{}, makeLights(t, 2), t.TempDir(), graxpertOptions())
	var se *StepError
	if !errors.As(err, &se) || !strings.Contains(err.Error(), "GraXpert isn't set up") {
		t.Fatalf("err = %v", err)
	}
	if r.has("seqplatesolve") {
		t.Error("the stack went on without background extraction")
	}
}

func TestStackLightsGraXpertCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	gx := &fakeExtractor{cancel: cancel}
	_, err := StackLights(ctx, &fakeRunner{}, gx, Hooks{}, makeLights(t, 3), t.TempDir(), graxpertOptions())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(gx.calls) != 1 {
		t.Errorf("went on after the cancel: %v", gx.calls)
	}
}

func TestMergeStacksGraXpert(t *testing.T) {
	src := t.TempDir()
	a, b := filepath.Join(src, "a.fit"), filepath.Join(src, "b.fit")
	touch(nil, a)
	touch(nil, b)
	work := t.TempDir()
	r := &fakeRunner{}
	gx := &fakeExtractor{}
	if _, err := MergeStacks(context.Background(), r, gx, Hooks{}, []string{a, b}, work, graxpertOptions()); err != nil {
		t.Fatal(err)
	}
	if len(gx.calls) != 4 || !r.has("seqplatesolve stacks_ ") {
		t.Fatalf("calls = %v, cmds:\n%s", gx.calls, strings.Join(r.cmds, "\n"))
	}
	// The copies the stacks were linked from are never modified.
	for _, n := range []string{"stack_001.fit", "stack_002.fit"} {
		if c, _ := os.ReadFile(filepath.Join(work, "merge-in", n)); string(c) != "x" {
			t.Errorf("%s was modified: %q", n, c)
		}
	}
}
