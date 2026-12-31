package stacking

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const brokenPixel = "XPIXSZ  = 1.35041777824537E-09"

// solution is a plate solution of 3.672″/px at 162.914 mm: 2.9 µm pixels.
var solution = []string{"FOCALLEN=              162.914", "CD1_1   =          -0.00102000", "CD2_1   =           0.00000000"}

func TestOpticsFix(t *testing.T) {
	binning := []string{"update_key XBINNING 1", "update_key YBINNING 1"}
	for name, c := range map[string]struct {
		cards []string
		want  []string // nil = refused
	}{
		"no binning card":         {[]string{"XPIXSZ  =         2.9000000954"}, binning},
		"no pixel size":           {nil, binning},
		"binned":                  {[]string{"XPIXSZ  =                  5.8", "XBINNING=                    2"}, []string{"update_key XBINNING 2", "update_key YBINNING 2"}},
		"broken, solved":          {append([]string{brokenPixel}, solution...), append(slices.Clone(binning), "update_key XPIXSZ 2.9003", "update_key YPIXSZ 2.9003")},
		"broken, without a solve": {[]string{brokenPixel, "FOCALLEN=                160.0"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "s.fit")
			writeFITS(t, p, c.cards...)
			got, err := opticsFix(p)
			if (err != nil) != (c.want == nil) || !slices.Equal(got, c.want) {
				t.Errorf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

// The binning is set before every solve that is saved, and nothing is solved
// with a pixel size that would make Siril take all the memory.
func TestSolvesAreSafe(t *testing.T) {
	dir := t.TempDir()
	good, bad := filepath.Join(dir, "good.fit"), filepath.Join(dir, "bad.fit")
	writeFITS(t, good, "XPIXSZ  =         2.9000000954")
	writeFITS(t, bad, brokenPixel)

	r := &fakeRunner{stars: func(int) string { return "" }} // link copies the files
	if _, err := MergeStacks(context.Background(), r, nil, Hooks{}, []string{good, good}, t.TempDir(), DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplySPCC(context.Background(), r, Hooks{}, good, filepath.Join(dir, "good_spcc"), "Sony IMX585", "UV/IR Block"); err != nil {
		t.Fatal(err)
	}
	solves := 0
	for i, c := range r.cmds {
		if strings.HasPrefix(c, "platesolve") {
			solves++
			if r.cmds[i-2] != "update_key XBINNING 1" || r.cmds[i-1] != "update_key YBINNING 1" {
				t.Errorf("solve %d comes after %q", solves, r.cmds[i-2:i])
			}
		}
	}
	if solves != 3 {
		t.Errorf("%d solves, want 3", solves)
	}

	r = &fakeRunner{stars: func(int) string { return "" }}
	if _, err := MergeStacks(context.Background(), r, nil, Hooks{}, []string{bad, good}, t.TempDir(), DefaultOptions()); err == nil {
		t.Error("merged a stack with an impossible pixel size")
	}
	if _, err := ApplySPCC(context.Background(), r, Hooks{}, bad, filepath.Join(dir, "bad_spcc"), "Sony IMX585", "UV/IR Block"); err == nil {
		t.Error("calibrated a stack with an impossible pixel size")
	}
	if r.has("platesolve") || r.has("seqplatesolve") {
		t.Errorf("solved it anyway: %q", r.cmds)
	}
}
