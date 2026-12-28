package app

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/hawawa4/eirin/internal/nativestack"
	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// NativeStackerInfo describes the detected (or configured) eirin-stack
// executable.
type NativeStackerInfo = nativestack.Info

// NativeStackerReport is eirin-stack's own check of its setup (GPU, ONNX
// Runtime, models, catalogues).
type NativeStackerReport = nativestack.Report

// CheckNativeStacker looks for the configured eirin-stack executable.
func (a *App) CheckNativeStacker() NativeStackerInfo {
	return nativestack.Check(a.nativeStackerExecutable())
}

// NativeStackerDoctor runs eirin-stack's setup check. It reports problems
// in the report itself; an error means the stacker couldn't be run at all.
func (a *App) NativeStackerDoctor() (NativeStackerReport, error) {
	exe := a.nativeStackerExecutable()
	if !nativestack.Check(exe).Available {
		return NativeStackerReport{}, fmt.Errorf("eirin-stack not found (%s)", exe)
	}
	return nativestack.Doctor(context.Background(), exe, nil)
}

// SelectNativeStackerExecutable opens a file picker to locate eirin-stack.
func (a *App) SelectNativeStackerExecutable() (string, error) {
	return a.wails.Dialog.OpenFile().
		SetTitle("Select the eirin-stack executable").
		PromptForSingleSelection()
}

// SetNativeStackerPath persists the eirin-stack executable. Pass "" to look
// next to Eirin, then on PATH.
func (a *App) SetNativeStackerPath(path string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	return a.store().Set(store.KeyNativeStackerPath, path)
}

func (a *App) nativeStackerExecutable() string {
	return nativestack.Executable(a.store().Load().NativeStackerPath)
}

// requireNativeStacker fails if opts use the native engine and eirin-stack
// can't be found.
func (a *App) requireNativeStacker(opts stacking.Options) error {
	if !opts.Native() {
		return nil
	}
	exe := a.nativeStackerExecutable()
	if !nativestack.Check(exe).Available {
		return fmt.Errorf("eirin-stack not found (%s) — set its location in Settings, or stack with Siril", exe)
	}
	return nil
}

// errNoPositions: too few of the lights have a sky position to tell.
var errNoPositions = errors.New("not enough positions")

// mosaicSpread tells whether a project's lights form a mosaic, from their
// positions in the library and their scope's field.
func (a *App) mosaicSpread(projectFolder string) (stacking.MosaicSpread, error) {
	entries, err := projectfs.ListFrames(projectFolder)
	if err != nil {
		return stacking.MosaicSpread{}, err
	}
	var paths []string
	for _, e := range entries {
		if e.Subdir == projectfs.DirLights {
			paths = append(paths, e.SourcePath)
		}
	}
	byPath, err := a.store().GetFrames(paths)
	if err != nil {
		return stacking.MosaicSpread{}, err
	}
	frames := make([]store.Frame, 0, len(byPath))
	for _, p := range paths {
		if f, ok := byPath[p]; ok {
			frames = append(frames, f)
		}
	}
	return a.spreadOf(frames)
}

// spreadOf is the mosaic spread of frames, measured against the field of
// the scope most of them were taken with.
func (a *App) spreadOf(frames []store.Frame) (stacking.MosaicSpread, error) {
	count := map[string]int{}
	var ps []stacking.Pointing
	for _, f := range frames {
		if hasPosition(f) {
			ps = append(ps, stacking.Pointing{RA: *f.RA, Dec: *f.Dec})
			count[f.Telescope]++
		}
	}
	if len(ps) < 4 {
		return stacking.MosaicSpread{Pointings: len(ps)}, errNoPositions
	}
	scopes := make([]string, 0, len(count))
	for s := range count {
		scopes = append(scopes, s)
	}
	sort.Slice(scopes, func(i, j int) bool {
		if count[scopes[i]] != count[scopes[j]] {
			return count[scopes[i]] > count[scopes[j]]
		}
		return scopes[i] < scopes[j]
	})
	field := a.scopeFields(frames, medianScales(frames))[scopes[0]].ShortSideDeg()
	if field <= 0 {
		return stacking.MosaicSpread{Pointings: len(ps)}, errNoPositions
	}
	return stacking.DetectMosaic(ps, field), nil
}

// nativeFraming resolves the form's framing choice for a project's lights:
// auto becomes mosaic or min from the lights' positions, or is left to the
// stacker (which reads the subs' headers) when the library can't tell; full
// becomes mosaic (to be left uncropped) or max.
func (a *App) nativeFraming(projectFolder string, opts stacking.Options) (framing, detail string) {
	switch opts.Framing {
	case stacking.FramingMin:
		return nativestack.FramingMin, "chosen in the form"
	case stacking.FramingMosaic:
		return nativestack.FramingMosaic, "chosen in the form"
	}
	single := nativestack.FramingMin
	if opts.Framing == stacking.FramingFull {
		single = nativestack.FramingMax
	}
	s, err := a.mosaicSpread(projectFolder)
	if err != nil {
		if opts.Framing == stacking.FramingFull {
			return single, "chosen in the form"
		}
		return nativestack.FramingAuto, ""
	}
	detail = fmt.Sprintf("%d subs spread up to %.2f° from their centre, %.2f° field", s.Pointings, s.SpreadDeg, s.FieldDeg)
	if s.Mosaic {
		return nativestack.FramingMosaic, detail
	}
	return single, detail
}
