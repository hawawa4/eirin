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
	failSolve     bool   // seqplatesolve runs but solves nothing
	failCommand   string // a command prefix whose script fails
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
	cwd := ""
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
				touch(nil, filepath.Join(out, fmt.Sprintf("%s_%05d.fit", fields[1], i)))
			}
		case "calibrate":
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
			touch(nil, unq(c)+".fit")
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
	out, err := StackLights(context.Background(), r, Hooks{Step: func(s string) { steps = append(steps, s) }}, lights, work, DefaultOptions())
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
	if apply := r.find("seqapplyreg"); !strings.Contains(apply, "-filter-round=97%") || !strings.Contains(apply, "-filter-wfwhm=97%") || !strings.Contains(apply, "-filter-bkg=97%") || strings.Contains(apply, "-filter-nbstars") {
		t.Errorf("filters: %q", apply)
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
	if _, err := StackLights(context.Background(), r, Hooks{}, lights, t.TempDir(), o); err != nil {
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
	if _, err := StackLights(context.Background(), r, Hooks{Warn: func(s string) { warned = append(warned, s) }}, makeLights(t, 2), t.TempDir(), DefaultOptions()); err != nil {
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
	_, err := StackLights(context.Background(), r, Hooks{}, makeLights(t, 2), t.TempDir(), DefaultOptions())
	var se *StepError
	if !errors.As(err, &se) || se.Step != "Debayering" || !strings.Contains(err.Error(), "something broke") {
		t.Fatalf("err = %v", err)
	}
}

func TestStackLightsNeedsTwoFrames(t *testing.T) {
	if _, err := StackLights(context.Background(), &fakeRunner{}, Hooks{}, makeLights(t, 1), t.TempDir(), DefaultOptions()); err == nil {
		t.Fatal("want error for a single frame")
	}
}

func TestStackLightsCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &fakeRunner{cancelOnStack: cancel}
	_, err := StackLights(ctx, r, Hooks{}, makeLights(t, 2), t.TempDir(), DefaultOptions())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestStackLightsCleanUp(t *testing.T) {
	work := t.TempDir()
	o := DefaultOptions()
	o.CleanUp = true
	if _, err := StackLights(context.Background(), &fakeRunner{}, Hooks{}, makeLights(t, 2), work, o); err != nil {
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
	out, err := MergeStacks(context.Background(), r, Hooks{}, []string{b, a}, work, DefaultOptions())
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
	merge := r.find("stack ")
	for _, want := range []string{"rej none", "-weight=nbstack", "-overlap_norm", "-maximize", "-out=merged"} {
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
	out, err := MergeStacks(context.Background(), r, Hooks{}, []string{src}, t.TempDir(), DefaultOptions())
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
