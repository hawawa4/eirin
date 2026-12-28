package stacking

import "testing"

func TestOptionsNormalize(t *testing.T) {
	o := Options{FilterRoundness: 0, FilterWFWHM: 150, FilterBackground: 42.123, Weighting: "bogus", FeatherAmount: 1, SPCCFilter: "x", Telescope: "Dwarf"}.Normalize()
	if o.FilterRoundness != 100 || o.FilterWFWHM != 100 || o.FilterBackground != 42.12 {
		t.Errorf("filters = %+v", o)
	}
	if o.Weighting != WeightNoise || o.FeatherAmount != 5 || o.SPCCFilter != SPCCFilterAuto || o.Telescope != TelescopeAuto {
		t.Errorf("normalized = %+v", o)
	}
	n := DefaultOptions()
	n.SPCC, n.Feather, n.BackgroundExtraction, n.RestrictFraming = true, true, true, true
	n = n.ForNight()
	if n.SPCC || n.Feather || n.BackgroundExtraction || n.RestrictFraming || !n.FilterFrames {
		t.Errorf("ForNight = %+v", n)
	}
}

func TestOptionsNormalizeBackground(t *testing.T) {
	// Options remembered before the GraXpert method existed have none of its
	// fields: they must come out as the default (Siril, 2 passes, 0.7).
	o := Options{Engine: EngineSiril, BackgroundExtraction: true}.Normalize()
	if o.BackgroundMethod != BGESiril || o.GraXpertPasses != 2 || o.GraXpertSmoothing != 0.7 || o.UsesGraXpert() {
		t.Errorf("legacy options = %+v", o)
	}
	o = Options{Engine: EngineSiril, BackgroundExtraction: true, BackgroundMethod: BGEGraXpert, GraXpertPasses: 9, GraXpertSmoothing: 1.5}.Normalize()
	if o.GraXpertPasses != MaxGraXpertPasses || o.GraXpertSmoothing != 1 || !o.UsesGraXpert() {
		t.Errorf("clamped = %+v", o)
	}
	o = Options{BackgroundExtraction: true, BackgroundMethod: "bogus", GraXpertSmoothing: 0.456}.Normalize()
	if o.BackgroundMethod != BGESiril || o.GraXpertSmoothing != 0.46 {
		t.Errorf("unknown method = %+v", o)
	}
	if (Options{BackgroundMethod: BGEGraXpert}).UsesGraXpert() {
		t.Error("GraXpert is only used when background extraction is on")
	}
}

func TestOptionsNormalizeNative(t *testing.T) {
	// Options remembered before the native engine existed: the default engine, auto framing.
	o := Options{}.Normalize()
	if !o.Native() || o.Framing != FramingAuto {
		t.Errorf("legacy options = %+v", o)
	}
	if o.BGESmoothing != 0 {
		t.Errorf("an explicit 0 smoothing must stay 0, got %v", o.BGESmoothing)
	}
	o = Options{Engine: "gpu", Framing: "cog", BGESmoothing: 3}.Normalize()
	if !o.Native() || o.Framing != FramingAuto || o.BGESmoothing != 1 {
		t.Errorf("unknown values = %+v", o)
	}
	o = Options{Engine: EngineNative, Framing: FramingMosaic, BGESmoothing: 0.123, BackgroundExtraction: true, BackgroundMethod: BGEGraXpert}.Normalize()
	if !o.Native() || o.Framing != FramingMosaic || o.BGESmoothing != 0.12 {
		t.Errorf("native = %+v", o)
	}
	if o.UsesGraXpert() {
		t.Error("the native engine never runs GraXpert")
	}
	if d := DefaultOptions(); !d.Native() || d.BGESmoothing != DefaultBGESmoothing || d.Framing != FramingAuto {
		t.Errorf("defaults = %+v", d)
	}
	if d := DefaultOptions(); d.FilterRoundness != 98 || d.FilterWFWHM != 99 || d.FilterBackground != 99 || d.FilterStarCount != 99 {
		t.Errorf("default filters = %+v", d)
	}
}

func TestMinStacked(t *testing.T) {
	o := DefaultOptions()
	if got := o.MinStacked(); got != 95 {
		t.Errorf("default filters: %v", got)
	}
	o.FilterRoundness = 80
	if got := o.MinStacked(); got != 77 {
		t.Errorf("roundness 80: %v", got)
	}
	o.FilterFrames = false
	if got := o.MinStacked(); got != 95 {
		t.Errorf("no filters: %v", got)
	}
}
