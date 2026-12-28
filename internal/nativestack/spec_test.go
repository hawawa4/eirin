package nativestack

import (
	"encoding/json"
	"strings"
	"testing"
)

// The field names must match stacker/src/job.rs, which refuses unknown fields.
func TestSpecJSONFieldNames(t *testing.T) {
	feather := 32.0
	s := Spec{
		Version: SpecVersion,
		Subs:    []string{"/l/a.fit", "/l/b.fit"},
		WorkDir: "/p/.eirin/native",
		Stack: StackSpec{
			Framing: FramingMosaic, MosaicCrop: "rotate", Weighting: "noise", Feather: &feather,
			Keep: Keep{FWHM: 97, Round: 97, Bkg: 97, Stars: 100}, Drizzle: 1, Pixfrac: 0.8,
		},
		BGE:      BGESpec{Enabled: true, Smoothing: 0.1},
		Color:    ColorSpec{Enabled: true, Sensor: "ZWO Seestar S50 Pro", Filter: "ZWO Seestar LP", Whiteref: DefaultWhiteRef},
		Outputs:  Outputs{Stack: "/p/s.fit", BGE: "/p/b.fit", Color: "/p/c.fit"},
		CopyKeys: IdentityKeys,
		Keywords: []Keyword{{Key: "EIRINSTK", Value: "stack", Comment: "Stacked by Eirin"}},
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"version":1,"subs":["/l/a.fit","/l/b.fit"],"work_dir":"/p/.eirin/native",` +
		`"stack":{"framing":"mosaic","mosaic_crop":"rotate","keep":{"fwhm":97,"round":97,"bkg":97,"stars":100},"weighting":"noise","feather":32,"drizzle":1,"pixfrac":0.8,"cpu":false},` +
		`"bge":{"enabled":true,"smoothing":0.1},` +
		`"color":{"enabled":true,"sensor":"ZWO Seestar S50 Pro","filter":"ZWO Seestar LP","whiteref":"Average Spiral Galaxy"},` +
		`"outputs":{"stack":"/p/s.fit","bge":"/p/b.fit","color":"/p/c.fit"},` +
		`"copy_keys":["TELESCOP","CREATOR","INSTRUME"],` +
		`"keywords":[{"key":"EIRINSTK","value":"stack","comment":"Stacked by Eirin"}]}`
	if string(b) != want {
		t.Fatalf("spec JSON\n got %s\nwant %s", b, want)
	}

	// Optional parts are left out, so the stacker uses its defaults.
	b, _ = json.Marshal(Spec{Version: 1, Outputs: Outputs{Stack: "/s.fit"}})
	for _, k := range []string{`"calibration"`, `"feather"`, `"bge":"`, `"copy_keys"`, `"keywords"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("%s should be omitted: %s", k, b)
		}
	}
}
