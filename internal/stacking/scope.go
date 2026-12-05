package stacking

import (
	"regexp"
	"strings"
)

// Seestar models, as eirin labels them (see internal/telescopes).
const (
	ModelS30    = "S30"
	ModelS30Pro = "S30 Pro"
	ModelS50    = "S50"
	ModelS50Pro = "S50 Pro"
)

// Models lists the supported Seestar models.
var Models = []string{ModelS30, ModelS30Pro, ModelS50, ModelS50Pro}

// IsKnownModel reports whether m is one of Models.
func IsKnownModel(m string) bool {
	for _, x := range Models {
		if x == m {
			return true
		}
	}
	return false
}

var modelRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(S50|S30)(?:[\s_-]?(Pro))?(?:[^a-z0-9]|$)`)

// DetectModel identifies the Seestar model from header values: the TELESCOP
// tag ("S50 Pro_8dc7900b"), CREATOR ("ZWO Seestar S30 Pro") or INSTRUME
// ("Seestar S50", "imx585"). The first value that names a model wins; ""
// when none does.
func DetectModel(values ...string) string {
	for _, v := range values {
		if m := modelRe.FindStringSubmatch(v); m != nil {
			model := strings.ToUpper(m[1])
			if m[2] != "" {
				model += " Pro"
			}
			return model
		}
	}
	for _, v := range values {
		// The S30 Pro writes its sensor as INSTRUME.
		if strings.EqualFold(strings.TrimSpace(v), "imx585") {
			return ModelS30Pro
		}
	}
	return ""
}

// spccSensors maps a model to its OSC sensor name in Siril's SPCC database
// (siril-spcc-database/osc_sensors). The S30 Pro has no entry of its own; it
// uses the Sony IMX585 it is built on.
var spccSensors = map[string]string{
	ModelS30:    "ZWO Seestar S30",
	ModelS30Pro: "Sony IMX585",
	ModelS50:    "ZWO Seestar S50",
	ModelS50Pro: "ZWO Seestar S50 Pro",
}

// SPCCSensor returns the SPCC sensor name for a model ("" if unknown).
func SPCCSensor(model string) string { return spccSensors[model] }

// SPCC filter names in Siril's SPCC database (osc_filters).
const (
	spccFilterUVIR = "UV/IR Block"
	spccFilterLP   = "ZWO Seestar LP"
)

// SPCCFilterName resolves a SPCCFilter* choice to the SPCC filter name; with
// SPCCFilterAuto it follows the frames' FILTER header (Seestar writes IRCUT
// or LP).
func SPCCFilterName(choice, filterHeader string) string {
	switch choice {
	case SPCCFilterLP:
		return spccFilterLP
	case SPCCFilterBroadband:
		return spccFilterUVIR
	}
	if strings.EqualFold(strings.TrimSpace(filterHeader), "LP") {
		return spccFilterLP
	}
	return spccFilterUVIR
}
