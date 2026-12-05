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
