//go:build !server

package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/nativestack"
	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/stacking"
)

// The native engine's outputs, in the work folder, before they get their
// final names.
const (
	nativeWorkSub   = "native" // the stacker's own scratch folder
	nativeStackName = "native_stack.fit"
	nativeBGEName   = "native_bge.fit"
	nativeSPCCName  = "native_spcc.fit"
)

// runNative runs one native job in workDir, after clearing the outputs of a
// previous run (the stacker never overwrites a file), and logs which subs
// were left out.
func runNative(ctx context.Context, run *stackRun, workDir string, job stacking.NativeJob, opts StackingOptions) (stacking.NativeResult, error) {
	if err := os.MkdirAll(workDir, 0o750); err != nil {
		return stacking.NativeResult{}, err
	}
	job.WorkDir = filepath.Join(workDir, nativeWorkSub)
	job.Outputs = nativestack.Outputs{
		Stack: filepath.Join(workDir, nativeStackName),
		BGE:   filepath.Join(workDir, nativeBGEName),
		Color: filepath.Join(workDir, nativeSPCCName),
	}
	for _, p := range []string{job.Outputs.Stack, job.Outputs.BGE, job.Outputs.Color} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return stacking.NativeResult{}, err
		}
	}
	res, err := stacking.StackLightsNative(ctx, run.native, run.hooks, job, opts)
	if len(res.Frames) > 0 {
		run.summary, run.unregistered = stacking.FramesSummary(res.Frames, ""), 0
		run.writeLog(run.summary)
		for _, f := range res.Frames {
			if !f.Registered {
				run.unregistered++
			}
			if !f.Kept {
				run.writeLog(fmt.Sprintf("  left out %s: %s", filepath.Base(f.File), strings.Join(f.Reasons, ", ")))
			}
		}
	}
	return res, err
}

// stackProjectNative stacks a standard project's lights with the native
// engine, background extraction and SPCC included, and saves the outputs in
// the project folder: the stack, then its _bge and _spcc versions.
func (a *App) stackProjectNative(ctx context.Context, run *stackRun, projectFolder, workDir string, plan StackPlan, opts StackingOptions) ([]string, int, error) {
	job := stacking.NativeJob{
		Subs: stacking.ListFITS(filepath.Join(projectFolder, projectfs.DirLights)),
		BGE:  opts.BackgroundExtraction,
		Keys: []stacking.Keyword{{Key: stacking.KeyStackKind, Value: "stack", Comment: "Stacked by Eirin"}},
	}
	job.Framing = a.logFraming(run, projectFolder, opts)
	job.Uncropped = opts.Framing == stacking.FramingFull
	if opts.SPCC {
		model, filterHdr := scopeOfSubs(plan, job.Subs)
		if opts.Telescope != stacking.TelescopeAuto && opts.Telescope != "" {
			model = opts.Telescope
		}
		job.Sensor = stacking.SPCCSensor(model)
		job.Filter = stacking.SPCCFilterName(opts.SPCCFilter, filterHdr)
		job.SPCC = job.Sensor != ""
		if !job.SPCC {
			run.warn("SPCC skipped: couldn't tell which Seestar took the frames (choose the telescope in the form).")
		}
	}
	res, err := runNative(ctx, run, workDir, job, opts)
	if err != nil {
		return nil, 0, err
	}

	info, err := stacking.ReadStackInfo(res.Stack)
	if err != nil {
		return nil, 0, fmt.Errorf("reading the stack: %w", err)
	}
	run.hooks.Step("Saving")
	stem := filepath.Base(stacking.UniqueStem(projectFolder, stacking.OutputStem(info, "", "stack", time.Local)))
	var outputs []string
	for _, o := range []struct{ src, suffix string }{{res.Stack, ""}, {res.BGE, "_bge"}, {res.Color, "_spcc"}} {
		if o.src == "" {
			continue
		}
		dst := stacking.UniqueStem(projectFolder, stem+o.suffix) + filepath.Ext(o.src)
		if err := moveNoOverwrite(o.src, dst); err != nil {
			return outputs, info.StackCount, fmt.Errorf("saving %s: %w", filepath.Base(dst), err)
		}
		outputs = append(outputs, dst)
	}
	return outputs, info.StackCount, nil
}

// scopeOfSubs is the Seestar model and FILTER of a project's lights: from
// the library (plan), else from the first sub's header, as the Siril path
// reads them from the stack's.
func scopeOfSubs(plan StackPlan, subs []string) (model, filter string) {
	model, filter = plan.Telescope, plan.Filter
	if (model == "" || filter == "") && len(subs) > 0 {
		if h, err := stacking.ReadStackInfo(subs[0]); err == nil {
			if model == "" {
				model = stacking.DetectModel(h.Telescope, h.Creator, h.Instrument)
			}
			if filter == "" {
				filter = h.Filter
			}
		}
	}
	return model, filter
}

// stackLightsNativeOnly stacks a project's lights with the native engine
// for a Siril merge with its stacks/: the plain stack, nothing applied.
func (a *App) stackLightsNativeOnly(ctx context.Context, run *stackRun, projectFolder, workDir string, opts StackingOptions) (string, error) {
	job := stacking.NativeJob{Subs: stacking.ListFITS(filepath.Join(projectFolder, projectfs.DirLights))}
	job.Framing = a.logFraming(run, projectFolder, opts)
	job.Uncropped = opts.Framing == stacking.FramingFull
	res, err := runNative(ctx, run, workDir, job, opts)
	return res.Stack, err
}

// stackNightNative is stackNightSiril with the native engine: the full
// framing (so stacks of different nights still overlap fully when merged),
// nothing applied on top.
func (a *App) stackNightNative(ctx context.Context, run *stackRun, lightsDir, workDir, night string, keys []stacking.Keyword, opts StackingOptions) (string, stacking.StackInfo, string, error) {
	job := stacking.NativeJob{Subs: stacking.ListFITS(lightsDir), Framing: nativestack.FramingMax, Keys: keys}
	res, err := runNative(ctx, run, workDir, job, opts)
	if err != nil {
		return "", stacking.StackInfo{}, "", err
	}
	info, err := stacking.ReadStackInfo(res.Stack)
	if err != nil {
		return "", info, "", fmt.Errorf("reading the stack: %w", err)
	}
	stem := stacking.OutputStem(info, night, "night", time.Local)
	local := stacking.UniqueStem(workDir, stem) + filepath.Ext(res.Stack)
	if err := moveNoOverwrite(res.Stack, local); err != nil {
		return "", info, "", err
	}
	return local, info, stem, nil
}

// logFraming resolves the framing of a project's lights and says how.
func (a *App) logFraming(run *stackRun, projectFolder string, opts StackingOptions) string {
	framing, detail := a.nativeFraming(projectFolder, opts)
	if detail != "" {
		run.hooks.Line(fmt.Sprintf("Framing: %s (%s)", framing, detail))
	}
	return framing
}

// moveNoOverwrite moves src to dst, copying across file systems, and fails
// rather than replace an existing dst.
func moveNoOverwrite(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", dst)
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := projectfs.CopyNoOverwrite(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}
