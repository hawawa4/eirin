// Package stacking stacks Seestar subs with Siril's command-line interface,
// without opening Siril: a port of the steps of the Naztronomy "Smart
// Telescope Preprocessing" script (link → debayer → [background extraction] →
// plate-solve registration → apply registration with frame filters → stack),
// driven step by step through siril -s so each step reports progress and can
// be cancelled. It also merges stacks (e.g. per-night stacks) into one,
// weighting each by its noise or by the number of subs in it (STACKCNT).
//
// Only Seestar data is supported: no calibration frames, no drizzle.
package stacking

import "math"

// Weighting methods for the stack (Siril's -weight=). Merging stacks has two:
// by noise (WeightNoise), and by number of subs with any other choice.
const (
	WeightNone    = ""
	WeightNoise   = "noise"
	WeightNbStars = "nbstars"
	WeightWFWHM   = "wfwhm"
)

// Stacking engines (Options.Engine).
const (
	EngineSiril  = "siril"  // Siril scripts, step by step
	EngineNative = "native" // eirin-stack, Eirin's GPU stacker (internal/nativestack)
)

// Framing choices of the native engine (Options.Framing).
const (
	FramingAuto   = ""       // mosaic if the subs look like one (DetectMosaic), else min
	FramingMin    = "min"    // the largest rectangle 90% of the frames cover: no ragged edges or empty corners
	FramingMosaic = "mosaic" // every frame on one large canvas, cropped to the data
	FramingFull   = "full"   // everything any frame covers, uncropped: nothing is lost if the subs go
)

// DefaultBGESmoothing is the native engine's background smoothing (0–1).
const DefaultBGESmoothing = 0.1

// Background extraction methods (Options.BackgroundMethod).
const (
	BGESiril    = "siril"    // Siril's seqsubsky: a polynomial fit, on every frame
	BGEGraXpert = "graxpert" // GraXpert's AI model, on every frame
)

// GraXpert background extraction settings.
const (
	DefaultGraXpertPasses    = 2
	MaxGraXpertPasses        = 4
	DefaultGraXpertSmoothing = 0.7
)

// SPCC filter choices.
const (
	SPCCFilterAuto      = "auto"      // from the FILTER header: LP → Seestar LP, else broadband
	SPCCFilterBroadband = "broadband" // UV/IR block (Seestar IRCUT)
	SPCCFilterLP        = "lp"        // ZWO Seestar LP
)

// TelescopeAuto detects the Seestar model from the frames' headers.
const TelescopeAuto = "auto"

// Options are the stacking form's values. A nightly (per-night) stack uses
// only the frame filters, weighting, clean-up, DeleteSubs and Destination:
// it is "just the stack" (full framing, no background extraction, no
// feathering, no SPCC); see ForNight.
type Options struct {
	// Engine is EngineSiril or EngineNative.
	Engine string `json:"engine"`

	// Frame filters (seqapplyreg -filter-*): each keeps the best N% of frames
	// by that criterion; 100 keeps all.
	FilterFrames     bool    `json:"filterFrames"`
	FilterRoundness  float64 `json:"filterRoundness"`
	FilterWFWHM      float64 `json:"filterWfwhm"`
	FilterBackground float64 `json:"filterBackground"`
	FilterStarCount  float64 `json:"filterStarCount"`

	// Weighting is one of the Weight* constants ("" = no weighting).
	Weighting string `json:"weighting"`

	Feather       bool `json:"feather"`
	FeatherAmount int  `json:"featherAmount"`

	// RestrictFraming keeps the output canvas to the reference frame
	// (-framing=current) instead of the union of all frames (-framing=max).
	RestrictFraming bool `json:"restrictFraming"`

	// Native engine only: Framing is a Framing* choice (RestrictFraming is
	// Siril's), and BGESmoothing the smoothing of its background extraction,
	// which runs once on the stack rather than on every frame.
	Framing      string  `json:"framing"`
	BGESmoothing float64 `json:"bgeSmoothing"`

	// BackgroundExtraction extracts the background of every frame before
	// registration (of every stack, when stacks are merged), with
	// BackgroundMethod: Siril's seqsubsky or GraXpert's AI model.
	BackgroundExtraction bool   `json:"backgroundExtraction"`
	BackgroundMethod     string `json:"backgroundMethod"`
	// GraXpert method only: how many times it runs on each frame (each pass
	// works on the previous one's result), and its smoothing (0–1).
	GraXpertPasses    int     `json:"graxpertPasses"`
	GraXpertSmoothing float64 `json:"graxpertSmoothing"`

	// SPCC colour-calibrates the result (plate solve + spcc); the
	// uncalibrated stack is kept too.
	SPCC       bool   `json:"spcc"`
	SPCCFilter string `json:"spccFilter"`
	// Telescope is TelescopeAuto or a model ("S30", "S30 Pro", "S50", "S50 Pro").
	Telescope string `json:"telescope"`

	// CleanUp deletes the intermediate files once the stack is saved.
	CleanUp bool `json:"cleanUp"`

	// Nightly projects only.
	// DeleteSubs deletes each night's subs from the library once its stack
	// has been saved to the library.
	DeleteSubs bool `json:"deleteSubs"`
	// Destination is the library folder the per-night stacks are copied to.
	Destination string `json:"destination"`
}

// DefaultOptions returns the form's initial values.
func DefaultOptions() Options {
	return Options{
		Engine:            EngineNative,
		FilterFrames:      true,
		FilterRoundness:   98,
		FilterWFWHM:       99,
		FilterBackground:  99,
		FilterStarCount:   99,
		Weighting:         WeightNoise,
		Feather:           false,
		FeatherAmount:     20,
		RestrictFraming:   false,
		BackgroundMethod:  BGESiril,
		GraXpertPasses:    DefaultGraXpertPasses,
		GraXpertSmoothing: DefaultGraXpertSmoothing,
		Framing:           FramingAuto,
		BGESmoothing:      DefaultBGESmoothing,
		SPCC:              false,
		SPCCFilter:        SPCCFilterAuto,
		Telescope:         TelescopeAuto,
		CleanUp:           true,
	}
}

// Normalize clamps out-of-range values and replaces unknown choices with
// their defaults.
func (o Options) Normalize() Options {
	clampPct := func(v float64) float64 {
		if math.IsNaN(v) || v <= 0 || v > 100 {
			return 100
		}
		return math.Round(v*100) / 100
	}
	o.FilterRoundness = clampPct(o.FilterRoundness)
	o.FilterWFWHM = clampPct(o.FilterWFWHM)
	o.FilterBackground = clampPct(o.FilterBackground)
	o.FilterStarCount = clampPct(o.FilterStarCount)
	switch o.Engine {
	case EngineSiril, EngineNative:
	default:
		o.Engine = EngineNative
	}
	switch o.Framing {
	case FramingAuto, FramingMin, FramingMosaic, FramingFull:
	default:
		o.Framing = FramingAuto
	}
	switch {
	case math.IsNaN(o.BGESmoothing) || o.BGESmoothing < 0:
		o.BGESmoothing = DefaultBGESmoothing
	case o.BGESmoothing > 1:
		o.BGESmoothing = 1
	default:
		o.BGESmoothing = math.Round(o.BGESmoothing*100) / 100
	}
	switch o.Weighting {
	case WeightNone, WeightNoise, WeightNbStars, WeightWFWHM:
	default:
		o.Weighting = WeightNoise
	}
	if o.FeatherAmount < 5 {
		o.FeatherAmount = 5
	}
	if o.FeatherAmount > 2000 {
		o.FeatherAmount = 2000
	}
	switch o.BackgroundMethod {
	case BGESiril, BGEGraXpert:
	default:
		o.BackgroundMethod = BGESiril
	}
	switch {
	case o.GraXpertPasses <= 0:
		o.GraXpertPasses = DefaultGraXpertPasses
	case o.GraXpertPasses > MaxGraXpertPasses:
		o.GraXpertPasses = MaxGraXpertPasses
	}
	switch {
	case math.IsNaN(o.GraXpertSmoothing) || o.GraXpertSmoothing <= 0:
		o.GraXpertSmoothing = DefaultGraXpertSmoothing
	case o.GraXpertSmoothing > 1:
		o.GraXpertSmoothing = 1
	default:
		o.GraXpertSmoothing = math.Round(o.GraXpertSmoothing*100) / 100
	}
	switch o.SPCCFilter {
	case SPCCFilterAuto, SPCCFilterBroadband, SPCCFilterLP:
	default:
		o.SPCCFilter = SPCCFilterAuto
	}
	if o.Telescope != TelescopeAuto && !IsKnownModel(o.Telescope) {
		o.Telescope = TelescopeAuto
	}
	return o
}

// UsesGraXpert reports whether the run will call GraXpert.
func (o Options) UsesGraXpert() bool {
	return o.Engine != EngineNative && o.BackgroundExtraction && o.BackgroundMethod == BGEGraXpert
}

// Native reports whether the native engine stacks the lights.
func (o Options) Native() bool { return o.Engine == EngineNative }

// MinStacked is the share of the subs (percent) that a stack made with these
// options must hold before its subs may be deleted: what the frame filters
// leave at the least when every sub was aligned, and 95% at most.
func (o Options) MinStacked() float64 {
	least := 100.0
	if o.FilterFrames {
		for _, keep := range []float64{o.FilterRoundness, o.FilterWFWHM, o.FilterBackground, o.FilterStarCount} {
			least -= 100 - keep
		}
	}
	return max(0, min(95, least))
}

// ForNight returns the options a per-night stack actually uses: the stack
// only, with full framing and nothing applied on top.
func (o Options) ForNight() Options {
	o = o.Normalize()
	o.Feather = false
	o.RestrictFraming = false
	o.BackgroundExtraction = false
	o.SPCC = false
	return o
}
