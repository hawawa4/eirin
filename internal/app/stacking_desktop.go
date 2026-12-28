//go:build !server

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hawawa4/eirin/internal/importer"
	"github.com/hawawa4/eirin/internal/nativestack"
	"github.com/hawawa4/eirin/internal/projectfs"
	sirilpkg "github.com/hawawa4/eirin/internal/siril"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// stackLogName is the full Siril log of the last stack, in the project's
// work folder.
const stackLogName = "stack.log"

// StartProjectStack stacks a standard project in the background, like the
// Naztronomy script would in Siril: its lights are stacked, then merged with
// any stacks in stacks/ (weighted by their sub counts). The result is saved
// in the project folder (plus a colour-calibrated copy with SPCC), where it
// shows up among the project's stacked files. Progress is emitted as
// "stacking:progress"; the options are remembered for the project.
func (a *App) StartProjectStack(projectFolder string, opts StackingOptions) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	p, err := a.projectByFolder(projectFolder)
	if err != nil {
		return err
	}
	if p.Kind == store.ProjectKindNightly {
		return errors.New("this is a per-night project: stack its nights instead")
	}
	opts = opts.Normalize()
	plan, err := a.GetStackPlan(projectFolder)
	if err != nil {
		return err
	}
	var stacks []string
	for _, s := range plan.Stacks {
		if s.Missing {
			return fmt.Errorf("the stack %s is no longer in the library — remove it from the project first", s.Name)
		}
		stacks = append(stacks, s.Path)
	}
	switch {
	case plan.Lights == 0 && len(stacks) == 0:
		return errors.New("nothing to stack: add light frames or stacks to the project first")
	case plan.Lights == 1:
		return errors.New("a single light frame can't be stacked: add more, or remove it")
	case plan.Lights == 0 && len(stacks) == 1:
		return errors.New("a single stack has nothing to merge with: add more stacks or lights")
	}
	// The native engine stacks the lights; merging with stacks/ is Siril's.
	exe, err := a.stackingExecutableIf(!opts.Native() || len(stacks) > 0)
	if err != nil {
		return err
	}
	if err := a.requireGraXpert(opts); err != nil {
		return err
	}
	if plan.Lights >= 2 {
		if err := a.requireNativeStacker(opts); err != nil {
			return err
		}
	}
	a.rememberStackOptions(p.ID, opts)

	ctx, err := a.stacks.begin(p, "project")
	if err != nil {
		return err
	}
	go a.runProjectStack(ctx, exe, projectFolder, plan, stacks, opts)
	return nil
}

// StartNightStacks stacks the given sessions of a nightly project one after
// another in the background. Each night's stack is saved to the library
// (opts.Destination) and indexed; with opts.DeleteSubs, that night's subs
// are then deleted from the library (and remembered, so a later import
// doesn't copy them back). A failed night is reported and skipped: its subs
// are never deleted.
func (a *App) StartNightStacks(projectFolder string, sessionKeys []string, opts StackingOptions) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	p, err := a.projectByFolder(projectFolder)
	if err != nil {
		return err
	}
	if p.Kind != store.ProjectKindNightly {
		return errors.New("this isn't a per-night project")
	}
	if len(sessionKeys) == 0 {
		return errors.New("choose the nights to stack")
	}
	saved := opts.Normalize() // remembered as entered (the form shows them all)
	opts = opts.ForNight()
	if opts.Destination == "" {
		return errors.New("choose the library folder the stacks are saved to")
	}
	if err := a.validateOutputDest(opts.Destination); err != nil {
		return err
	}
	for _, k := range sessionKeys {
		if k == "" || strings.ContainsAny(k, `/\`) || k == "." || k == ".." {
			return fmt.Errorf("invalid session %q", k)
		}
		if n := stacking.CountFITS(filepath.Join(projectfs.SessionDir(projectFolder, k), projectfs.DirLights)); n < 2 {
			return fmt.Errorf("the night %s has %d light frame(s): at least 2 are needed", k, n)
		}
	}
	exe, err := a.stackingExecutableIf(!opts.Native())
	if err != nil {
		return err
	}
	if err := a.requireNativeStacker(opts); err != nil {
		return err
	}
	a.rememberStackOptions(p.ID, saved)

	ctx, err := a.stacks.begin(p, "nights")
	if err != nil {
		return err
	}
	go a.runNightStacks(ctx, exe, p, sessionKeys, opts)
	return nil
}

// stackingExecutableIf is stackingExecutable when Siril is needed, else "".
func (a *App) stackingExecutableIf(needed bool) (string, error) {
	if !needed {
		return "", nil
	}
	return a.stackingExecutable()
}

func (a *App) stackingExecutable() (string, error) {
	exe := a.sirilCliExecutable()
	if info := sirilpkg.CheckSiril(exe); !info.Available {
		return "", fmt.Errorf("siril not found (%s) — set its location in Settings", exe)
	}
	return exe, nil
}

func (a *App) rememberStackOptions(projectID int64, opts StackingOptions) {
	b, err := json.Marshal(opts)
	if err != nil {
		return
	}
	if err := a.store().SetProjectStackOptions(projectID, string(b)); err != nil {
		slog.Warn("stacking: remember options", "err", err)
	}
}

// stackRun is the plumbing shared by a project stack and a run of nights:
// the Siril, GraXpert and native runners, the hooks that feed progress, and
// the log file.
type stackRun struct {
	a        *App
	runner   stacking.SirilRunner
	graxpert stacking.GraXpertRunner
	native   nativestack.Runner
	hooks    stacking.Hooks
	logMu    sync.Mutex
	log      *os.File
}

func (a *App) newStackRun(exe, workDir string) *stackRun {
	r := &stackRun{a: a}
	if err := os.MkdirAll(workDir, 0o750); err == nil {
		path := filepath.Join(workDir, stackLogName)
		if f, err := os.Create(path); err == nil {
			r.log = f
			a.emitStacking(true, func(s *StackingStatus) { s.LogFile = path })
		}
	}
	r.runner = stacking.SirilRunner{Exe: exe, Raw: r.writeLog}
	r.graxpert = stacking.GraXpertRunner{Exe: a.graxpertExecutable(), Raw: r.writeLog}
	r.native = nativestack.ExecRunner{Exe: a.nativeStackerExecutable(), Raw: r.writeLog}
	r.hooks = stacking.Hooks{
		Step: func(label string) {
			r.writeLog("=== " + label)
			a.emitStacking(true, func(s *StackingStatus) { s.Step = label })
		},
		// Progress within a step (the native engine's frame counts): shown,
		// not logged.
		Progress: func(label string) {
			a.emitStacking(false, func(s *StackingStatus) { s.Step = label })
		},
		Line: func(msg string) {
			a.emitStacking(false, func(s *StackingStatus) { s.Log = append(s.Log, msg) })
		},
		Warn: r.warn,
	}
	return r
}

func (r *stackRun) warn(msg string) {
	r.writeLog("!!! " + msg)
	slog.Warn("stacking: " + msg)
	r.a.emitStacking(true, func(s *StackingStatus) { s.Warnings = append(s.Warnings, msg) })
}

func (r *stackRun) writeLog(line string) {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	if r.log != nil {
		fmt.Fprintln(r.log, line)
	}
}

func (r *stackRun) close() {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	if r.log != nil {
		_ = r.log.Close()
		r.log = nil
	}
}

// end finishes the job with err's phase and emits the final status.
func (a *App) endStacking(err error) {
	phase, msg := StackPhaseDone, ""
	switch {
	case errors.Is(err, context.Canceled):
		phase = StackPhaseCancelled
	case err != nil:
		phase, msg = StackPhaseFailed, err.Error()
	}
	a.emitEvent("stacking:progress", a.stacks.finish(phase, msg))
}

func (a *App) runProjectStack(ctx context.Context, exe, projectFolder string, plan StackPlan, stacks []string, opts StackingOptions) {
	workDir := filepath.Join(projectFolder, projectfs.DirWork)
	run := a.newStackRun(exe, workDir)
	defer run.close()
	res := StackingResult{Outputs: []string{}}

	outputs, count, err := a.stackProject(ctx, run, projectFolder, workDir, plan, stacks, opts)
	res.Outputs, res.StackCount = outputs, count
	res.OK = err == nil && len(outputs) > 0
	if err != nil {
		res.Error = err.Error()
	}
	if opts.CleanUp && !errors.Is(err, context.Canceled) {
		cleanWork(workDir)
	}
	a.emitStacking(true, func(s *StackingStatus) { s.Results = append(s.Results, res) })
	a.endStacking(err)
}

// stackProject runs a standard project's stack and returns the files saved
// in the project folder (the stack, then its SPCC copy) and its sub count.
func (a *App) stackProject(ctx context.Context, run *stackRun, projectFolder, workDir string, plan StackPlan, stacks []string, opts StackingOptions) ([]string, int, error) {
	if opts.Native() && plan.Lights >= 2 && len(stacks) == 0 {
		return a.stackProjectNative(ctx, run, projectFolder, workDir, plan, opts)
	}
	var result string
	if plan.Lights >= 2 {
		var lights string
		var err error
		if opts.Native() {
			lights, err = a.stackLightsNativeOnly(ctx, run, projectFolder, workDir, opts)
		} else {
			lights, err = stacking.StackLights(ctx, run.runner, run.graxpert, run.hooks, filepath.Join(projectFolder, projectfs.DirLights), workDir, opts)
		}
		if err != nil {
			return nil, 0, err
		}
		result = lights
	}
	if len(stacks) > 0 {
		inputs := stacks
		if result != "" {
			inputs = append(append([]string{}, stacks...), result)
		}
		mergeOpts := opts
		if opts.Native() {
			// No native merge yet: Siril merges, with its own background
			// extraction (never GraXpert, which the form didn't offer).
			mergeOpts.Engine, mergeOpts.BackgroundMethod = stacking.EngineSiril, stacking.BGESiril
			run.hooks.Line("Merging with Siril: the native engine doesn't merge stacks yet.")
		}
		merged, err := stacking.MergeStacks(ctx, run.runner, run.graxpert, run.hooks, inputs, workDir, mergeOpts)
		if err != nil {
			return nil, 0, err
		}
		result = merged
	}

	info, err := stacking.ReadStackInfo(result)
	if err != nil {
		return nil, 0, fmt.Errorf("reading the stack: %w", err)
	}
	stem := stacking.OutputStem(info, "", "stack", time.Local)
	saved, err := stacking.SaveStack(ctx, run.runner, run.hooks, result, stacking.UniqueStem(projectFolder, stem),
		[]stacking.Keyword{{Key: stacking.KeyStackKind, Value: "stack", Comment: "Stacked by Eirin"}})
	if err != nil {
		return nil, 0, err
	}
	outputs := []string{saved}

	if opts.SPCC {
		model := opts.Telescope
		if model == stacking.TelescopeAuto || model == "" {
			model = stacking.DetectModel(info.Telescope, info.Creator, info.Instrument)
		}
		if model == "" {
			model = plan.Telescope
		}
		filterHdr := info.Filter
		if filterHdr == "" {
			filterHdr = plan.Filter
		}
		sensor := stacking.SPCCSensor(model)
		if sensor == "" {
			run.warn("SPCC skipped: couldn't tell which Seestar took the frames (choose the telescope in the form).")
		} else {
			stemSPCC := strings.TrimSuffix(filepath.Base(saved), filepath.Ext(saved)) + "_spcc"
			spcc, err := stacking.ApplySPCC(ctx, run.runner, run.hooks, saved, stacking.UniqueStem(projectFolder, stemSPCC),
				sensor, stacking.SPCCFilterName(opts.SPCCFilter, filterHdr))
			switch {
			case errors.Is(err, context.Canceled):
				return outputs, info.StackCount, err
			case err != nil:
				run.warn("SPCC failed, the uncalibrated stack is kept: " + err.Error())
			default:
				outputs = append(outputs, spcc)
			}
		}
	}
	return outputs, info.StackCount, nil
}

// cleanWork deletes a work folder's intermediate files, keeping the log.
func cleanWork(workDir string) {
	entries, err := os.ReadDir(workDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() == stackLogName {
			continue
		}
		_ = os.RemoveAll(filepath.Join(workDir, e.Name()))
	}
}

func (a *App) runNightStacks(ctx context.Context, exe string, p store.ProjectRow, keys []string, opts StackingOptions) {
	run := a.newStackRun(exe, filepath.Join(p.Folder, projectfs.DirWork))
	defer run.close()
	a.emitStacking(true, func(s *StackingStatus) { s.SessionCount = len(keys) })

	failed := 0
	var lastErr error
	for i, key := range keys {
		if ctx.Err() != nil {
			break
		}
		a.emitStacking(true, func(s *StackingStatus) {
			s.Session, s.SessionIndex = key, i
			s.Log = append(s.Log, fmt.Sprintf("──── Night %d of %d: %s ────", i+1, len(keys), key))
		})
		run.writeLog(fmt.Sprintf("######## Night %d of %d: %s", i+1, len(keys), key))
		res := a.stackNight(ctx, run, p, key, opts)
		if !res.OK {
			failed++
			lastErr = errors.New(res.Error)
		}
		a.emitStacking(true, func(s *StackingStatus) { s.Results = append(s.Results, res) })
	}

	var err error
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case failed == len(keys):
		err = lastErr
		if failed > 1 {
			err = fmt.Errorf("all %d nights failed; last error: %v", failed, lastErr)
		}
	case failed > 0:
		run.warn(fmt.Sprintf("%d of %d nights failed (see the results).", failed, len(keys)))
	}
	a.endStacking(err)
}

// stackNight stacks one session of a nightly project, saves the stack to the
// library, and deletes the subs if asked.
func (a *App) stackNight(ctx context.Context, run *stackRun, p store.ProjectRow, key string, opts StackingOptions) StackingResult {
	res := StackingResult{Session: key, Outputs: []string{}}
	fail := func(err error) StackingResult {
		res.Error = err.Error()
		if errors.Is(err, context.Canceled) {
			res.Error = "cancelled"
		}
		return res
	}
	sessDir := projectfs.SessionDir(p.Folder, key)
	lightsDir := filepath.Join(sessDir, projectfs.DirLights)
	workDir := filepath.Join(sessDir, projectfs.DirWork)

	entries, err := projectfs.ListSessionFrames(p.Folder, key)
	if err != nil {
		return fail(err)
	}
	res.Subs = len(entries)
	srcs := make([]string, len(entries))
	for i, e := range entries {
		srcs[i] = e.SourcePath
	}
	frames, _ := a.store().GetFrames(srcs)
	session := stacking.Session{Night: sessionNightFromKey(key)}
	meta := store.DirMeta{}
	for _, s := range srcs {
		if f, ok := frames[s]; ok {
			session = stacking.SessionOf(f.DateObs, f.Object, f.Telescope, f.Filter, time.Local)
			meta = store.DirMeta{Object: f.Object, Telescope: f.Telescope, Instrument: f.Instrument, Filter: f.Filter}
			break
		}
	}

	keys := []stacking.Keyword{
		{Key: stacking.KeyStackKind, Value: "night", Comment: "Eirin per-night stack"},
		{Key: stacking.KeyNight, Value: session.Night, Comment: "Observing night (local, evening date)"},
	}
	stackNight := a.stackNightSiril
	if opts.Native() {
		stackNight = a.stackNightNative
	}
	local, info, stem, err := stackNight(ctx, run, lightsDir, workDir, session.Night, keys, opts)
	if err != nil {
		return fail(err)
	}
	res.StackCount = info.StackCount

	// Into the library, under a name no other file has.
	run.hooks.Step("Saving to the library")
	if err := os.MkdirAll(opts.Destination, 0o750); err != nil {
		return fail(fmt.Errorf("creating %s: %w", opts.Destination, err))
	}
	ext := filepath.Ext(local)
	dst := stacking.UniqueStem(opts.Destination, stem) + ext
	if err := projectfs.CopyNoOverwrite(local, dst); err != nil {
		return fail(fmt.Errorf("copying the stack to the library: %w", err))
	}
	hash, _ := importer.HashFilePrefix(dst)
	st, _ := os.Stat(dst)
	var size int64
	if st != nil {
		size = st.Size()
	}
	a.indexImportedFileWithMeta(importer.Candidate{SourcePath: local, RelativePath: filepath.Base(dst), DestPath: dst, FileSize: size, FileHash: hash}, meta)
	a.tagTelescopeByFOV(dst)
	res.Outputs = append(res.Outputs, dst)
	res.OK = true
	id, err := a.store().AddSessionStack(store.SessionStackRow{
		ProjectID: p.ID, SessionKey: key, StackPath: dst, StackCount: info.StackCount, Livetime: info.Livetime,
	})
	if err != nil {
		run.warn(fmt.Sprintf("%s: couldn't record the stack: %v", key, err))
	}
	a.emitEvent("library:updated", nil)

	if info.StackCount > 0 && info.StackCount < res.Subs {
		run.warn(fmt.Sprintf("%s: %d of %d subs made it into the stack (the rest failed plate solving/registration or the frame filters).", key, info.StackCount, res.Subs))
	}

	if opts.DeleteSubs {
		if ctx.Err() != nil {
			// Cancelled after the stack was saved: keep the subs, the user stopped.
			run.warn(key + ": cancelled before deleting the subs; they were kept.")
		} else {
			run.hooks.Step("Deleting the subs")
			n, err := a.deleteSessionSubs(p.Folder, key, dst)
			res.SubsDeleted = n
			if err != nil {
				run.warn(fmt.Sprintf("%s: %v", key, err))
			}
			if n > 0 && id > 0 {
				_ = a.store().MarkSessionStackSubsDeleted(id)
			}
			a.emitEvent("library:updated", nil)
		}
	}

	if opts.CleanUp {
		_ = os.RemoveAll(workDir) // the stack is in the library now
	}
	return res
}

// stackNightSiril stacks a night's lights with Siril and saves the stack in
// workDir with keys, under the night's output name. Returns the saved file,
// its header info and the name's stem.
func (a *App) stackNightSiril(ctx context.Context, run *stackRun, lightsDir, workDir, night string, keys []stacking.Keyword, opts StackingOptions) (string, stacking.StackInfo, string, error) {
	stack, err := stacking.StackLights(ctx, run.runner, run.graxpert, run.hooks, lightsDir, workDir, opts)
	if err != nil {
		return "", stacking.StackInfo{}, "", err
	}
	info, err := stacking.ReadStackInfo(stack)
	if err != nil {
		return "", info, "", fmt.Errorf("reading the stack: %w", err)
	}
	stem := stacking.OutputStem(info, night, "night", time.Local)
	local, err := stacking.SaveStack(ctx, run.runner, run.hooks, stack, stacking.UniqueStem(workDir, stem), keys)
	return local, info, stem, err
}

// deleteSessionSubs deletes a session's subs from the library (files and
// records) after its stack was saved as stackPath, and removes the session's
// links to them. Only light frames inside the library root are deleted.
// Their hashes are remembered first, so the importer never copies them back.
// Returns how many subs were deleted.
func (a *App) deleteSessionSubs(projectFolder, key, stackPath string) (int, error) {
	entries, err := projectfs.ListSessionFrames(projectFolder, key)
	if err != nil {
		return 0, err
	}
	root := filepath.Clean(a.store().Load().RootFolder)
	if root == "" || root == "." {
		return 0, errors.New("library root not configured; subs kept")
	}
	srcs := make([]string, len(entries))
	for i, e := range entries {
		srcs[i] = e.SourcePath
	}
	frames, err := a.store().GetFrames(srcs)
	if err != nil {
		return 0, err
	}
	var victims []string
	var tombs []store.DeletedSub
	skipped := 0
	for _, e := range entries {
		f, ok := frames[e.SourcePath]
		rel, relErr := filepath.Rel(root, e.SourcePath)
		inside := relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
		// The file must be there, at that very path: with the NAS gone, every
		// sub would look deleted already and lose its record.
		real, realErr := filepath.EvalSymlinks(e.Path)
		if !ok || f.FrameType != store.FrameTypeLight || !inside || realErr != nil || real != e.SourcePath {
			skipped++
			continue
		}
		hash := f.FileHash
		if hash == "" {
			hash, _ = importer.HashFilePrefix(e.SourcePath)
		}
		victims = append(victims, e.SourcePath)
		tombs = append(tombs, store.DeletedSub{FileHash: hash, NasPath: e.SourcePath, StackPath: stackPath})
	}
	if err := a.store().AddDeletedSubs(tombs); err != nil {
		return 0, fmt.Errorf("couldn't record the subs before deleting them (kept): %w", err)
	}
	var deleted []string
	failed := 0
	for _, p := range victims {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed++
			continue
		}
		deleted = append(deleted, p)
	}
	if err := a.store().BatchDeleteFrames(deleted); err != nil {
		slog.Warn("stacking: delete sub records", "err", err)
	}
	// Drop the session's links (or copies) to the deleted subs.
	gone := map[string]bool{}
	for _, p := range deleted {
		gone[p] = true
	}
	for _, e := range entries {
		if gone[e.SourcePath] {
			_ = os.Remove(e.Path)
		}
	}
	_ = os.Remove(filepath.Join(projectfs.SessionDir(projectFolder, key), projectfs.DirLights)) // only if empty

	var problems []string
	if failed > 0 {
		problems = append(problems, fmt.Sprintf("%d sub(s) couldn't be deleted", failed))
	}
	if skipped > 0 {
		problems = append(problems, fmt.Sprintf("%d file(s) kept (not library light frames)", skipped))
	}
	if len(problems) > 0 {
		return len(deleted), errors.New(strings.Join(problems, "; "))
	}
	return len(deleted), nil
}
