package stacking

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// starField is a list as findstar writes it: stars [from, to) of one sky, seen
// brighter by a factor, with pixels of a size in arcsec.
func starField(from, to int, brighter, pixel float64) string {
	var b strings.Builder
	b.WriteString("# 1000 stars found\n# star# layer B A beta X Y FWHMx FWHMy FWHMx FWHMy angle RMSE mag Sat Profile RA Dec\n")
	for i := from; i < to; i++ {
		mag := -float64(i%7) - 2.5*math.Log10(brighter)
		fmt.Fprintf(&b, "%d\t1\t0.01\t0.2\t-1.0\t10.0\t20.0\t3.00\t2.90\t%.4f\t%.4f\t0.0\t1e-3\t%.4f\t0\tGaussian\t%.6f\t%.6f\n",
			i, 3*pixel, 2.9*pixel, mag, math.Mod(359.9+float64(i)*0.01, 360), 10+float64(i*37%100)*0.01)
	}
	return b.String()
}

func TestParseStarList(t *testing.T) {
	list := starField(0, 3, 1, 3.7) +
		"3\t1\t0.01\t0.9\t-1.0\t1\t2\t3\t3\t11.1\t11.1\t0\t1e-3\t-9.0\t1\tGaussian\t1.0\t2.0\n" + // saturated
		"4\t1\t0.01\t0.9\t-1.0\t1\t2\t3\t3\t11.1\t11.1\t0\t1e-3\t-9.0\t0\tGaussian\t0.0\t0.0\n" + // no position
		"garbage\n"
	stars, pixel := parseStarList(list)
	if len(stars) != 3 || math.Abs(pixel-3.7) > 0.01 {
		t.Errorf("%d stars, %.2f arcsec: %v", len(stars), pixel, stars)
	}
	if stars, pixel := parseStarList("# nothing\n"); len(stars) != 0 || pixel != 0 {
		t.Errorf("empty list: %v, %v", stars, pixel)
	}
}

func level(noise float64, list string) stackLevel {
	l := stackLevel{noise: noise}
	l.stars, l.arcsecPx = parseStarList(list)
	return l
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol*math.Abs(b) }

func TestMatchLevels(t *testing.T) {
	// The second is twice as bright with the same noise: four times the weight,
	// and halved to match.
	f, w, ok := matchLevels([]stackLevel{level(0.001, starField(0, 50, 1, 3.7)), level(0.001, starField(0, 60, 2, 3.7))})
	if !ok || !near(f[0], 1, 1e-3) || !near(f[1], 0.5, 1e-3) || w[1] != weightScale || !near(float64(w[0]), weightScale/4, 1e-2) {
		t.Errorf("%v %v %v", f, w, ok)
	}
	// The same star brightness and noise on pixels half the size: worth the same,
	// with a quarter of the light per pixel.
	f, w, ok = matchLevels([]stackLevel{level(0.001, starField(0, 50, 1, 4)), level(0.001, starField(0, 50, 1, 2))})
	if !ok || !near(f[0], 0.25, 1e-3) || !near(f[1], 1, 1e-3) || !near(float64(w[0]), float64(w[1]), 1e-2) {
		t.Errorf("pixel size: %v %v %v", f, w, ok)
	}
	// Panels: the first and the last share no star, but both do with the middle.
	f, _, ok = matchLevels([]stackLevel{level(1, starField(0, 40, 1, 3)), level(1, starField(20, 70, 2, 3)), level(1, starField(50, 90, 4, 3))})
	if !ok || !near(f[0], 1, 1e-3) || !near(f[1], 0.5, 1e-3) || !near(f[2], 0.25, 1e-3) {
		t.Errorf("panels: %v %v", f, ok)
	}
	for name, l := range map[string][]stackLevel{
		"too few in common": {level(1, starField(0, 40, 1, 3)), level(1, starField(35, 80, 1, 3))},
		"no stars":          {level(1, starField(0, 40, 1, 3)), level(1, "")},
		"no noise":          {level(1, starField(0, 40, 1, 3)), level(0, starField(0, 40, 1, 3))},
	} {
		if _, _, ok := matchLevels(l); ok {
			t.Errorf("%s: matched", name)
		}
	}
}

func mergeTwo(t *testing.T, r Runner) (warnings []string, err error) {
	t.Helper()
	src := t.TempDir()
	var in []string
	rng := rand.New(rand.NewPCG(1, 2))
	const size = 400
	for i, n := range []int{30, 70} {
		p := filepath.Join(src, fmt.Sprintf("%d.fit", i))
		card := func(s string) string { return fmt.Sprintf("%-80s", s) }
		hdr := card("SIMPLE  =                    T") + card("BITPIX  =                  -32") + card("NAXIS   =                    2") +
			card(fmt.Sprintf("NAXIS1  = %20d", size)) + card(fmt.Sprintf("NAXIS2  = %20d", size)) + card(fmt.Sprintf("STACKCNT= %20d", n)) + card("END")
		file := []byte(fmt.Sprintf("%-2880s", hdr))
		for range size * size { // the same noise in both
			file = binary.BigEndian.AppendUint32(file, math.Float32bits(float32(0.1+0.001*rng.NormFloat64())))
		}
		if err := os.WriteFile(p, file, 0o600); err != nil {
			t.Fatal(err)
		}
		in = append(in, p)
	}
	h := Hooks{Warn: func(s string) { warnings = append(warnings, s) }}
	_, err = MergeStacks(context.Background(), r, nil, h, in, t.TempDir(), DefaultOptions())
	return warnings, err
}

func TestMergeStacksByNoise(t *testing.T) {
	r := &fakeRunner{stars: func(i int) string { return starField(0, 50, float64(i), 3.7) }}
	if warnings, err := mergeTwo(t, r); err != nil || len(warnings) > 0 {
		t.Fatalf("%v %v", warnings, err)
	}
	for _, want := range []string{"update_key STACKCNT 10000", "update_key STACKCNT 100"} {
		if !slices.Contains(r.cmds, want) {
			t.Errorf("no %q in %q", want, r.cmds)
		}
	}
	// The second is twice as bright: four times the weight, and halved.
	var factor float64
	weight := 0
	for _, c := range r.cmds {
		_, _ = fmt.Sscanf(c, "fmul %f", &factor) // the last one
		if weight == 0 {
			_, _ = fmt.Sscanf(c, "update_key STACKCNT %d", &weight)
		}
	}
	if !near(float64(weight), weightScale/4, 0.15) {
		t.Errorf("weight of the fainter stack: %d", weight)
	}
	if !near(factor, 0.5, 1e-3) {
		t.Errorf("the brighter stack was multiplied by %v", factor)
	}
	if m := r.find("stack "); !strings.Contains(m, "-norm=add ") || !strings.Contains(m, "-weight=nbstack") {
		t.Errorf("merge: %q", m)
	}
}

// Stacks that can't be compared are merged by their number of subs, untouched.
func TestMergeStacksByNoiseFallsBack(t *testing.T) {
	for name, r := range map[string]*fakeRunner{
		"no star list":   {},
		"findstar fails": {failCommand: "findstar"},
		"no common star": {stars: func(i int) string { return starField(100*i, 100*i+50, 1, 3.7) }},
	} {
		warnings, err := mergeTwo(t, r)
		if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "number of subs") {
			t.Errorf("%s: %v %v", name, warnings, err)
		}
		if m := r.find("stack "); !strings.Contains(m, "-norm=addscale") || r.has("update_key STACKCNT") {
			t.Errorf("%s: %q", name, r.cmds)
		}
	}
}
