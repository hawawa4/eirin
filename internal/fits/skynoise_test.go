package fits

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestSkyNoise(t *testing.T) {
	const w, h = 600, 500
	rng := rand.New(rand.NewPCG(1, 2))
	image := func(sigma float64) []float32 {
		px := make([]float32, w*h)
		for i := range px {
			// A sky with a gradient.
			px[i] = float32(0.1 + 0.05*float64(i%w)/w + sigma*rng.NormFloat64())
		}
		return px
	}
	plain := image(0.001)
	got, err := skyNoise(plain, w, h, 4)
	// 49 pixels, and the error of the sky level (the median of 392) under them.
	want := 0.001 * math.Sqrt(49+49*49*math.Pi/2/392)
	if err != nil || math.Abs(got/want-1) > 0.1 {
		t.Errorf("%v, want %v (%v)", got, want, err)
	}

	// Smoothing hides the noise between neighbours, not the noise of a star.
	smooth := make([]float32, w*h)
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					smooth[y*w+x] += plain[(y+dy)*w+x+dx] / 9
				}
			}
		}
	}
	if s, err := skyNoise(smooth, w, h, 4); err != nil || math.Abs(s/got-1) > 0.2 {
		t.Errorf("smoothed: %v, not %v (%v)", s, got, err)
	}

	// Stars and empty borders don't count.
	for range 300 {
		cx, cy := 5+rng.IntN(w-10), 5+rng.IntN(h-10)
		for dy := -3; dy <= 3; dy++ {
			for dx := -3; dx <= 3; dx++ {
				plain[(cy+dy)*w+cx+dx] += float32(0.3 * math.Exp(-float64(dx*dx+dy*dy)/3))
			}
		}
	}
	for i := range plain {
		if i%w < 200 {
			plain[i] = 0
		}
	}
	if s, err := skyNoise(plain, w, h, 4); err != nil || math.Abs(s/got-1) > 0.15 {
		t.Errorf("with stars: %v, not %v (%v)", s, got, err)
	}
	if _, err := skyNoise(make([]float32, w*h), w, h, 4); err == nil {
		t.Error("an empty image has a noise")
	}
}
