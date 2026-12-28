package stacking

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hawawa4/eirin/internal/nativestack"
)

// NativeJob is what a native stack makes: its subs, work folder and outputs.
type NativeJob struct {
	Subs    []string
	WorkDir string
	// Framing is a nativestack.Framing* mode, already resolved (never auto).
	Framing string
	// Uncropped keeps a mosaic's whole canvas, ragged edges included.
	Uncropped bool
	// BGE and SPCC say which extra outputs to make; Sensor and Filter are the
	// SPCC names (SPCCSensor, SPCCFilterName).
	BGE, SPCC      bool
	Sensor, Filter string
	Outputs        nativestack.Outputs
	Keys           []Keyword
}

// NativeResult is a finished native stack.
type NativeResult struct {
	Stack, BGE, Color string // final paths ("" when not made)
	StackCount        int
	Total             int // subs given
	Frames            []nativestack.Frame
}

// NativeSpec builds the job spec for o (pure).
func NativeSpec(o Options, job NativeJob) nativestack.Spec {
	o = o.Normalize()
	keep := nativestack.Keep{FWHM: 100, Round: 100, Bkg: 100, Stars: 100}
	if o.FilterFrames {
		keep = nativestack.Keep{FWHM: o.FilterWFWHM, Round: o.FilterRoundness, Bkg: o.FilterBackground, Stars: o.FilterStarCount}
	}
	weighting := o.Weighting
	if weighting == WeightNone {
		weighting = "none"
	}
	var feather *float64
	if o.Feather {
		f := float64(o.FeatherAmount)
		feather = &f
	}
	crop := "rotate"
	if job.Uncropped {
		crop = "none"
	}
	spec := nativestack.Spec{
		Version: nativestack.SpecVersion,
		Subs:    job.Subs,
		WorkDir: job.WorkDir,
		Stack: nativestack.StackSpec{
			Framing:    job.Framing,
			MosaicCrop: crop,
			Keep:       keep,
			Weighting:  weighting,
			Feather:    feather,
			Drizzle:    1,
			Pixfrac:    0.8,
		},
		BGE:      nativestack.BGESpec{Enabled: job.BGE, Smoothing: o.BGESmoothing},
		Color:    nativestack.ColorSpec{Enabled: job.SPCC, Sensor: job.Sensor, Filter: job.Filter, Whiteref: nativestack.DefaultWhiteRef},
		Outputs:  nativestack.Outputs{Stack: job.Outputs.Stack},
		CopyKeys: nativestack.IdentityKeys,
	}
	if job.BGE {
		spec.Outputs.BGE = job.Outputs.BGE
	}
	if job.SPCC {
		spec.Outputs.Color = job.Outputs.Color
	}
	for _, k := range job.Keys {
		spec.Keywords = append(spec.Keywords, nativestack.Keyword{Key: k.Key, Value: k.Value, Comment: k.Comment})
	}
	return spec
}

// stepLabels names the stacker's steps for the progress display.
var stepLabels = map[string]string{
	"analyze":  "Measuring frames",
	"register": "Registering frames",
	"stack":    "Stacking",
	"crop":     "Cropping to the data",
	"bge":      "Background extraction",
	"color":    "Colour calibration (SPCC)",
}

// StackLightsNative stacks job.Subs with the native engine (eirin-stack),
// making the outputs job asks for. A failed background extraction or SPCC
// is a warning; the stack itself must succeed.
func StackLightsNative(ctx context.Context, r nativestack.Runner, h Hooks, job NativeJob, o Options) (NativeResult, error) {
	res := NativeResult{Total: len(job.Subs)}
	if len(job.Subs) < 2 {
		return res, fmt.Errorf("at least 2 light frames are needed, got %d", len(job.Subs))
	}
	spec := NativeSpec(o, job)
	lastStep := ""
	err := r.Run(ctx, spec, func(ev nativestack.Event) {
		switch ev.Event {
		case "step":
			label := ev.Label
			if l, ok := stepLabels[ev.Step]; ok {
				label = l
			}
			if ev.Step != lastStep {
				lastStep = ev.Step
				h.step(label)
			}
			if ev.Done != nil && ev.Total != nil && *ev.Total > 0 {
				h.progress(fmt.Sprintf("%s — %d of %d", label, *ev.Done, *ev.Total))
			}
		case "framing":
			// Only the stacker's own choice (auto) is news.
			if ev.Detail != "" {
				h.line("Framing: " + ev.Mode + " (" + ev.Detail + ")")
			}
		case "log":
			h.line(ev.Msg)
		case "warning":
			h.warn(ev.Msg)
		case "frames":
			res.Frames = ev.Frames
			h.line(FramesSummary(ev.Frames, ev.Backend))
		case "output":
			switch ev.Kind {
			case "stack":
				res.Stack, res.StackCount = ev.Path, ev.StackCnt
			case "bge":
				res.BGE = ev.Path
			case "color":
				res.Color = ev.Path
			}
		}
	})
	if err != nil {
		return res, err
	}
	if res.Stack == "" {
		return res, fmt.Errorf("the stacker reported no stack")
	}
	return res, nil
}

// reasonLabels are the stacker's rejection reasons in plain words.
var reasonLabels = map[string]string{
	"registration": "didn't register",
	"fwhm":         "blurry (FWHM)",
	"roundness":    "elongated stars",
	"background":   "bright background",
	"stars":        "few stars",
}

// FramesSummary says how many subs were kept and why the others weren't.
func FramesSummary(frames []nativestack.Frame, backend string) string {
	kept := 0
	count := map[string]int{}
	for _, f := range frames {
		if f.Kept {
			kept++
			continue
		}
		for _, r := range f.Reasons {
			count[r]++
		}
	}
	msg := fmt.Sprintf("Kept %d of %d subs", kept, len(frames))
	if len(count) > 0 {
		reasons := make([]string, 0, len(count))
		for r := range count {
			reasons = append(reasons, r)
		}
		sort.Slice(reasons, func(i, j int) bool {
			if count[reasons[i]] != count[reasons[j]] {
				return count[reasons[i]] > count[reasons[j]]
			}
			return reasons[i] < reasons[j]
		})
		parts := make([]string, len(reasons))
		for i, r := range reasons {
			l := reasonLabels[r]
			if l == "" {
				l = r
			}
			parts[i] = fmt.Sprintf("%d %s", count[r], l)
		}
		msg += "; left out: " + strings.Join(parts, ", ")
	}
	if backend != "" {
		msg += " (" + backend + ")"
	}
	return msg + "."
}
