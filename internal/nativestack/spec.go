package nativestack

// SpecVersion is the job spec version this package writes (stacker/src/job.rs
// SPEC_VERSION).
const SpecVersion = 1

// Framing modes.
const (
	FramingMin    = "min"    // the largest rectangle 90% of the frames cover: no ragged edges
	FramingMax    = "max"    // everything any frame covers (per-night stacks, for merging)
	FramingMosaic = "mosaic" // plate-solve every frame onto one canvas, crop to the data
	FramingAuto   = "auto"   // the stacker decides from the subs' pointings (mosaic or min)
)

// Spec is the job the stacker runs (JSON; field names match job.rs, which
// refuses unknown fields).
type Spec struct {
	Version     int          `json:"version"`
	Subs        []string     `json:"subs"`
	WorkDir     string       `json:"work_dir"`
	Calibration *Calibration `json:"calibration,omitempty"`
	Stack       StackSpec    `json:"stack"`
	BGE         BGESpec      `json:"bge"`
	Color       ColorSpec    `json:"color"`
	Outputs     Outputs      `json:"outputs"`
	CopyKeys    []string     `json:"copy_keys,omitempty"`
	Keywords    []Keyword    `json:"keywords,omitempty"`
}

// Calibration lists master calibration frames.
type Calibration struct {
	Dark string `json:"dark,omitempty"`
	Flat string `json:"flat,omitempty"`
	Bias string `json:"bias,omitempty"`
}

type StackSpec struct {
	Framing    string   `json:"framing"`
	MosaicCrop string   `json:"mosaic_crop"`
	Keep       Keep     `json:"keep"`
	Weighting  string   `json:"weighting"`
	Feather    *float64 `json:"feather,omitempty"` // nil: 64 px for mosaics, 0 otherwise
	Drizzle    int      `json:"drizzle"`
	Pixfrac    float64  `json:"pixfrac"`
	CPU        bool     `json:"cpu"`
}

// Keep holds the frame filters: keep the best N% by each measure (100 = off).
type Keep struct {
	FWHM  float64 `json:"fwhm"`
	Round float64 `json:"round"`
	Bkg   float64 `json:"bkg"`
	Stars float64 `json:"stars"`
}

type BGESpec struct {
	Enabled   bool    `json:"enabled"`
	Smoothing float64 `json:"smoothing"`
}

type ColorSpec struct {
	Enabled  bool   `json:"enabled"`
	Sensor   string `json:"sensor"`
	Filter   string `json:"filter"`
	Whiteref string `json:"whiteref"`
}

// Outputs are final paths; BGE and Color only when that step is enabled.
type Outputs struct {
	Stack string `json:"stack"`
	BGE   string `json:"bge,omitempty"`
	Color string `json:"color,omitempty"`
}

// Keyword is a header card set on every output. Value is a string, number or
// boolean.
type Keyword struct {
	Key     string `json:"key"`
	Value   any    `json:"value"`
	Comment string `json:"comment,omitempty"`
}

// DefaultWhiteRef is SPCC's white reference.
const DefaultWhiteRef = "Average Spiral Galaxy"

// IdentityKeys are header cards copied from the first sub to the outputs
// (the stacker's writer keeps only an allowlist), so Eirin can tell which
// Seestar made a stack.
var IdentityKeys = []string{"TELESCOP", "CREATOR", "INSTRUME"}
