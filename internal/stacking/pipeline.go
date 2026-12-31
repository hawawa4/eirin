package stacking

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Hooks receive what a pipeline is doing. Any of them may be nil.
type Hooks struct {
	Step func(label string) // a step started
	Line func(msg string)   // one line of Siril's log
	Warn func(msg string)   // something went wrong but the run carries on
	// Progress updates the current step's label with how far it got (e.g.
	// "Measuring frames — 120 of 981"), without starting a new step.
	Progress func(label string)
}

func (h Hooks) step(label string) {
	if h.Step != nil {
		h.Step(label)
	}
}

func (h Hooks) line(msg string) {
	if h.Line != nil {
		h.Line(msg)
	}
}

func (h Hooks) progress(label string) {
	if h.Progress != nil {
		h.Progress(label)
	}
}

func (h Hooks) warn(msg string) {
	if h.Warn != nil {
		h.Warn(msg)
	}
}

// StepError is a Siril step that didn't finish successfully.
type StepError struct {
	Step string
	Tail []string // the last lines of Siril's log
}

func (e *StepError) Error() string {
	msg := lastMeaningful(e.Tail)
	if msg == "" {
		return e.Step + " failed in Siril"
	}
	return fmt.Sprintf("%s failed in Siril: %s", e.Step, msg)
}

// lastMeaningful picks the line of a failed step's log that best explains it.
func lastMeaningful(tail []string) string {
	for i := len(tail) - 1; i >= 0; i-- {
		l := strings.ToLower(tail[i])
		if strings.Contains(l, "error") || strings.Contains(l, "fail") || strings.Contains(l, "not ") || strings.Contains(l, "cannot") || strings.Contains(l, "no ") {
			return tail[i]
		}
	}
	for i := len(tail) - 1; i >= 0; i-- {
		l := strings.ToLower(tail[i])
		if !strings.HasPrefix(l, "setting cwd") && !strings.HasPrefix(l, "closing") {
			return tail[i]
		}
	}
	return ""
}

// Work folder layout, inside the folder a pipeline is given.
const (
	dirLightsWork = "process"  // the lights pipeline's sequences
	dirMergeIn    = "merge-in" // local copies of the stacks to merge
	dirMergeWork  = "merge"    // the merge pipeline's sequences
)

// fitsExts are the FITS extensions Siril may write (its SETEXT preference).
var fitsExts = []string{".fit", ".fits", ".fts"}

// FindFITS returns dir/stem with whichever FITS extension exists ("" if none).
func FindFITS(dir, stem string) string {
	for _, ext := range fitsExts {
		p := filepath.Join(dir, stem+ext)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// IsFITSName reports whether name has a FITS extension Siril sequences use.
func IsFITSName(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	for _, e := range fitsExts {
		if ext == e {
			return true
		}
	}
	return false
}

// CountFITS counts the FITS files (or links to them) directly in dir.
func CountFITS(dir string) int {
	return len(ListFITS(dir))
}

// ListFITS returns the FITS files (or links to them) directly in dir, by
// name.
func ListFITS(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries { // ReadDir sorts by name
		if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") && IsFITSName(e.Name()) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

type pipeline struct {
	ctx  context.Context
	r    Runner
	h    Hooks
	proc string // the folder the sequences live in
	opts Options
	gx   BackgroundExtractor // GraXpert; nil when it isn't available
}

// run executes one step; watch (may be nil) sees every log line too.
func (p *pipeline) run(label string, cmds []string, watch func(string)) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	p.h.step(label)
	ok, tail, err := p.r.Run(p.ctx, cmds, func(msg string) {
		if watch != nil {
			watch(msg)
		}
		p.h.line(msg)
	})
	if err != nil {
		return err
	}
	if !ok {
		return &StepError{Step: label, Tail: tail}
	}
	return nil
}

// cleanSeq deletes the files of the sequence seq (the files whose names start
// with it) from the work folder, if clean-up is on.
func (p *pipeline) cleanSeq(seq string) {
	if !p.opts.CleanUp {
		return
	}
	removePrefixed(p.proc, seq)
}

func removePrefixed(dir, prefix string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// requireLinked fails the step unless link made want files named prefix….
func (p *pipeline) requireLinked(step, prefix string, want int) error {
	entries, err := os.ReadDir(p.proc)
	if err != nil {
		return err
	}
	got := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) && IsFITSName(e.Name()) {
			got++
		}
	}
	if got != want {
		return &StepError{Step: step, Tail: []string{fmt.Sprintf("linked %d of %d files", got, want)}}
	}
	return nil
}

// requireSeq fails the step if Siril didn't create the sequence seq.
func (p *pipeline) requireSeq(step, seq string) error {
	if _, err := os.Stat(filepath.Join(p.proc, seq+".seq")); err != nil {
		return &StepError{Step: step, Tail: []string{"no sequence " + seq + " was created"}}
	}
	return nil
}

// register computes the registration of seq: plate solving (works across
// mosaics and different nights), falling back to star alignment when the
// solve fails altogether.
//
// Stacks of different sizes are first solved one by one (alone: their number,
// 0 for frames of one size): seqplatesolve looks for stars in an area of the
// first image's size, and crashes or hangs on a smaller one (Siril 1.4.4). It
// takes what is solved already as it is.
func (p *pipeline) register(seq string, alone int) error {
	for i := range alone {
		name := fmt.Sprintf("%s%05d", seq, i+1)
		fix, err := opticsFix(FindFITS(p.proc, name))
		if err != nil {
			return err
		}
		cmds := append([]string{"cd " + quote(p.proc), "load " + name}, fix...)
		cmds = append(cmds, "platesolve -force -order=4 -radius=25", "save "+name)
		if err := p.notFatal(p.run("Plate solving", cmds, nil)); err != nil {
			return err
		}
	}
	force := " -force"
	if alone > 0 {
		force = ""
	}
	solved := false
	err := p.run("Plate solving", []string{
		"cd " + quote(p.proc),
		"seqplatesolve " + seq + " -nocache" + force + " -disto=ps_distortion -order=4 -radius=25",
	}, func(msg string) {
		if strings.Contains(msg, "Astrometric registration computed") {
			solved = true
		}
	})
	if err == nil && solved {
		return nil
	}
	if p.ctx.Err() != nil {
		return p.ctx.Err()
	}
	p.h.warn("Plate solving failed; registering by star alignment instead.")
	return p.run("Registering (star alignment)", []string{
		"cd " + quote(p.proc),
		"register " + seq + " -2pass",
	}, nil)
}

// applyReg writes the registered sequence r_<seq>, keeping only the frames
// that pass the filters (when filter is true).
func (p *pipeline) applyReg(seq string, filter bool) error {
	args := []string{"seqapplyreg", seq, "-framing=" + framing(p.opts)}
	if filter {
		args = append(args, FilterArgs(p.opts)...)
	}
	if err := p.run("Aligning frames", []string{"cd " + quote(p.proc), strings.Join(args, " ")}, nil); err != nil {
		return err
	}
	return p.requireSeq("Aligning frames", "r_"+seq)
}

func framing(o Options) string {
	if o.RestrictFraming {
		return "current"
	}
	return "max"
}

// FilterArgs returns the seqapplyreg frame-filter arguments ("keep the best
// N%"); a filter at 100% keeps every frame and is left out.
func FilterArgs(o Options) []string {
	if !o.FilterFrames {
		return nil
	}
	var args []string
	add := func(flag string, v float64) {
		if v > 0 && v < 100 {
			args = append(args, fmt.Sprintf("-filter-%s=%s%%", flag, strconv.FormatFloat(v, 'f', -1, 64)))
		}
	}
	add("round", o.FilterRoundness)
	add("wfwhm", o.FilterWFWHM)
	add("bkg", o.FilterBackground)
	add("nbstars", o.FilterStarCount)
	return args
}

// StackCommand is the stack command for registered lights (sigma-clipped
// average, as the Naztronomy script).
func StackCommand(seq, out string, o Options) string {
	args := []string{"stack", seq, "rej", "3", "3", "-norm=addscale", "-output_norm", "-rgb_equal", "-maximize", "-filter-included", "-32b"}
	if o.Weighting != WeightNone {
		args = append(args, "-weight="+o.Weighting)
	}
	if o.Feather {
		args = append(args, fmt.Sprintf("-feather=%d", o.FeatherAmount))
	}
	return strings.Join(append(args, "-out="+out), " ")
}

// MergeCommand is the stack command for registered stacks: an average
// without rejection (too few images for it), normalised on the overlaps and
// weighted by each stack's STACKCNT. That is its sub count, so a night of 100
// subs counts ten times as much as a night of 10, unless matchStacks already
// brought the stacks to the same brightness (matched) and put weights by noise
// there: then only the sky level is normalised.
func MergeCommand(seq, out string, o Options, matched bool) string {
	norm := "-norm=addscale"
	if matched {
		norm = "-norm=add"
	}
	args := []string{"stack", seq, "rej", "none", norm, "-output_norm", "-overlap_norm", "-rgb_equal", "-maximize", "-filter-included", "-32b", "-weight=nbstack"}
	if o.Feather {
		args = append(args, fmt.Sprintf("-feather=%d", o.FeatherAmount))
	}
	return strings.Join(append(args, "-out="+out), " ")
}

// linkCommands link the FITS files of dir as <base>_00001.fit… in proc.
// link writes no .seq file: the next sequence command creates it.
func linkCommands(dir, base, proc string) []string {
	return []string{
		"cd " + quote(dir),
		"link " + base + " " + quote("-out="+proc),
	}
}

// lightsStackName is the lights pipeline's result, in its work folder.
const lightsStackName = "lights_stacked"

// StackLights stacks the FITS files in lightsDir (Seestar subs, usually links
// to the library), working in workDir/process, which is recreated. It returns
// the path of the stack, inside the work folder.
func StackLights(ctx context.Context, r Runner, gx BackgroundExtractor, h Hooks, lightsDir, workDir string, o Options) (string, error) {
	n := CountFITS(lightsDir)
	if n < 2 {
		return "", fmt.Errorf("need at least 2 light frames to stack, found %d in %s", n, lightsDir)
	}
	proc := filepath.Join(workDir, dirLightsWork)
	if err := os.RemoveAll(proc); err != nil {
		return "", fmt.Errorf("clearing old work files: %w", err)
	}
	if err := os.MkdirAll(proc, 0o750); err != nil {
		return "", err
	}
	p := &pipeline{ctx: ctx, r: r, gx: gx, h: h, proc: proc, opts: o}

	// link makes symlinks to the subs (no copy); calibrate reads through them
	// and writes debayered frames, so nothing ever writes to the library.
	if err := p.run(fmt.Sprintf("Linking %d lights", n), linkCommands(lightsDir, "lights", proc), nil); err != nil {
		return "", err
	}
	if err := p.requireLinked("Linking lights", "lights_", n); err != nil {
		return "", err
	}

	if err := p.run("Debayering", []string{
		"cd " + quote(proc),
		"calibrate lights_ -cfa -equalize_cfa -debayer",
	}, nil); err != nil {
		return "", err
	}
	if err := p.requireSeq("Debayering", "pp_lights_"); err != nil {
		return "", err
	}
	p.cleanSeq("lights_")
	seq := "pp_lights_"

	if o.BackgroundExtraction {
		next, err := p.extractBackground(seq)
		if err != nil {
			return "", err
		}
		if next != seq {
			p.cleanSeq(seq)
			seq = next
		}
	}

	if err := p.register(seq, 0); err != nil {
		return "", err
	}
	if err := p.applyReg(seq, true); err != nil {
		return "", err
	}
	p.cleanSeq(seq)
	seq = "r_" + seq

	if err := p.run("Stacking", []string{
		"cd " + quote(proc),
		StackCommand(seq, lightsStackName, o),
	}, nil); err != nil {
		return "", err
	}
	out := FindFITS(proc, lightsStackName)
	if out == "" {
		return "", &StepError{Step: "Stacking", Tail: []string{"Siril didn't write the stack"}}
	}
	p.cleanSeq(seq)
	if o.CleanUp {
		_ = os.RemoveAll(filepath.Join(proc, "cache"))
		_ = os.RemoveAll(filepath.Join(proc, "drizztmp"))
	}
	return out, nil
}

// mergeStackName is the merge pipeline's result, in its work folder.
const mergeStackName = "merged"

// MergeStacks registers and stacks existing stacks into one, weighted by noise
// (o.Weighting; see matchStacks) or by sub count. The result's STACKCNT is the
// number of subs in all of them. The inputs are copied into
// workDir/merge-in first, because plate solving writes WCS into the images
// it solves and the inputs usually are library files. It returns the path of
// the merged stack, inside the work folder. With a single input it returns
// that input's copy (there is nothing to merge).
func MergeStacks(ctx context.Context, r Runner, gx BackgroundExtractor, h Hooks, inputs []string, workDir string, o Options) (string, error) {
	if len(inputs) == 0 {
		return "", errors.New("no stacks to merge")
	}
	in := filepath.Join(workDir, dirMergeIn)
	proc := filepath.Join(workDir, dirMergeWork)
	for _, d := range []string{in, proc} {
		if err := os.RemoveAll(d); err != nil {
			return "", fmt.Errorf("clearing old work files: %w", err)
		}
		if err := os.MkdirAll(d, 0o750); err != nil {
			return "", err
		}
	}
	h.step(fmt.Sprintf("Copying %d stacks", len(inputs)))
	sorted := append([]string{}, inputs...)
	sort.Strings(sorted)
	copies := make([]string, 0, len(sorted))
	subs := 0 // in all stacks; one that doesn't say counts as one
	for i, src := range sorted {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		ext := strings.ToLower(filepath.Ext(src))
		if !IsFITSName(src) {
			return "", fmt.Errorf("%s isn't a FITS file", filepath.Base(src))
		}
		dst := filepath.Join(in, fmt.Sprintf("stack_%03d%s", i+1, ext))
		if err := copyFile(src, dst); err != nil {
			return "", fmt.Errorf("copying %s: %w", filepath.Base(src), err)
		}
		copies = append(copies, dst)
		info, _ := ReadStackInfo(dst)
		subs += max(1, info.StackCount)
	}
	if len(copies) == 1 {
		return copies[0], nil
	}

	p := &pipeline{ctx: ctx, r: r, gx: gx, h: h, proc: proc, opts: o}
	if err := p.run("Linking stacks", linkCommands(in, "stacks", proc), nil); err != nil {
		return "", err
	}
	if err := p.requireLinked("Linking stacks", "stacks_", len(copies)); err != nil {
		return "", err
	}
	seq := "stacks_"
	if o.BackgroundExtraction {
		next, err := p.extractBackground(seq)
		if err != nil {
			return "", err
		}
		seq = next
	}
	if err := p.register(seq, len(copies)); err != nil {
		return "", err
	}
	matched := false
	if o.Weighting == WeightNoise {
		var err error
		if matched, err = p.matchStacks(seq, len(copies)); err != nil {
			return "", err
		}
		if !matched {
			h.warn("The stacks couldn't be compared by their stars, so they are weighted by their number of subs instead of by noise.")
		}
	}
	// No frame filters: every stack is wanted, and few stacks make
	// percentile filters meaningless.
	if err := p.applyReg(seq, false); err != nil {
		return "", err
	}
	label := "Merging stacks (weighted by sub count)"
	cmds := []string{"cd " + quote(proc), MergeCommand("r_"+seq, mergeStackName, o, matched)}
	if matched {
		label = "Merging stacks (weighted by noise)"
		// Siril added up the weights: put the number of subs back.
		cmds = append(cmds, "load "+mergeStackName, fmt.Sprintf("update_key %s %d", keyStackCount, subs), "save "+mergeStackName)
	}
	if err := p.run(label, cmds, nil); err != nil {
		return "", err
	}
	out := FindFITS(proc, mergeStackName)
	if out == "" {
		return "", &StepError{Step: "Merging stacks", Tail: []string{"Siril didn't write the merged stack"}}
	}
	return out, nil
}

// Keyword is a FITS header card to set on a saved stack.
type Keyword struct {
	Key, Value, Comment string
}

// Marker keywords eirin writes on the stacks it makes.
const (
	// keyStackCount is the number of subs in a stack, and its weight in a merge.
	keyStackCount = "STACKCNT"
	// KeyStackKind is "night" on a per-night stack, "stack" on a project stack.
	KeyStackKind = "EIRINSTK"
	// KeyNight is the session night of a per-night stack (YYYY-MM-DD).
	KeyNight = "EIRINNGT"
)

// SaveStack loads src, sets keys, and saves it as dstStem (a path without
// extension; Siril adds its FITS extension). It returns the saved file.
func SaveStack(ctx context.Context, r Runner, h Hooks, src, dstStem string, keys []Keyword) (string, error) {
	cmds := []string{"load " + quote(src)}
	for _, k := range keys {
		cmds = append(cmds, fmt.Sprintf("update_key %s %s %s", k.Key, quote(k.Value), quote(k.Comment)))
	}
	cmds = append(cmds, "save "+quote(dstStem))
	p := &pipeline{ctx: ctx, r: r, h: h}
	if err := p.run("Saving the stack", cmds, nil); err != nil {
		return "", err
	}
	out := FindFITS(filepath.Dir(dstStem), filepath.Base(dstStem))
	if out == "" {
		return "", &StepError{Step: "Saving the stack", Tail: []string{"Siril didn't write " + filepath.Base(dstStem)}}
	}
	return out, nil
}

// ApplySPCC plate-solves and colour-calibrates src (SPCC with the Gaia DR3
// catalogue, local if installed) and saves the result as dstStem.
func ApplySPCC(ctx context.Context, r Runner, h Hooks, src, dstStem, sensor, filter string) (string, error) {
	p := &pipeline{ctx: ctx, r: r, h: h}
	fix, err := opticsFix(src)
	if err != nil {
		return "", err
	}
	cmds := append([]string{"load " + quote(src)}, fix...)
	cmds = append(cmds,
		"platesolve -force",
		"spcc "+strings.Join([]string{
			quote("-oscsensor=" + sensor),
			quote("-oscfilter=" + filter),
			quote("-whiteref=Average Spiral Galaxy"),
		}, " "),
		"save "+quote(dstStem),
	)
	if err := p.run("Colour calibration (SPCC)", cmds, nil); err != nil {
		return "", err
	}
	out := FindFITS(filepath.Dir(dstStem), filepath.Base(dstStem))
	if out == "" {
		return "", &StepError{Step: "Colour calibration (SPCC)", Tail: []string{"Siril didn't write " + filepath.Base(dstStem)}}
	}
	return out, nil
}

// UniqueStem returns dir/stem, or dir/stem_2, dir/stem_3, … if a FITS file
// (or any file named like one) already uses the name.
func UniqueStem(dir, stem string) string {
	try := stem
	for n := 2; n < 1000; n++ {
		if FindFITS(dir, try) == "" {
			return filepath.Join(dir, try)
		}
		try = fmt.Sprintf("%s_%d", stem, n)
	}
	return filepath.Join(dir, try)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}
