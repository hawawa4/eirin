package fits

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// writeBandsFITS writes a w×h image of nch planes of noise with stars, one
// NaN and one negative pixel.
func writeBandsFITS(t *testing.T, w, h, nch int) string {
	t.Helper()
	var b []byte
	card := func(k, v string) { b = append(b, fmt.Sprintf("%-80s", fmt.Sprintf("%-8s= %20s", k, v))...) }
	card("SIMPLE", "T")
	card("BITPIX", "-32")
	card("NAXIS", "3")
	card("NAXIS1", fmt.Sprint(w))
	card("NAXIS2", fmt.Sprint(h))
	card("NAXIS3", fmt.Sprint(nch))
	b = append(b, fmt.Sprintf("%-80s", "END")...)
	for len(b)%fitsBlockSize != 0 {
		b = append(b, ' ')
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range w * h * nch {
		v := 0.1 + 0.01*rng.NormFloat64() + 0.05*float64(i%w)/float64(w)
		switch {
		case i == 5:
			v = math.NaN()
		case i == 6:
			v = -0.2
		case i%997 == 0:
			v = 0.9
		}
		b = binary.BigEndian.AppendUint32(b, math.Float32bits(float32(v)))
	}
	p := filepath.Join(t.TempDir(), "big.fit")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadShrunkMatchesDownsampleArea(t *testing.T) {
	path := writeBandsFITS(t, 1003, 211, 3)
	ph, px, err := readPixels(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range [][2]int{{400, 84}, {1003, 211}, {7, 3}} {
		got, err := readShrunk(path, ph, out[0], out[1])
		if err != nil {
			t.Fatal(err)
		}
		for c := range 3 {
			want := downsampleArea(px[c*1003*211:(c+1)*1003*211], 1003, 211, out[0], out[1])
			for i := range want {
				if math.Float32bits(want[i]) != math.Float32bits(got[c][i]) && want[i] == want[i] {
					t.Fatalf("%v plane %d pixel %d: %v, want %v", out, c, i, got[c][i], want[i])
				}
			}
		}
	}
}

// The full-size rows look exactly like the preview of an image small enough
// to be previewed at full size, whatever the bands.
func TestOpenRowsMatchesRender(t *testing.T) {
	for _, nch := range []int{1, 3} {
		path := writeBandsFITS(t, 300, 170, nch)
		for i := range 5 {
			stretch, finished := i%4, i == 4 // the last: a finished picture, as stored
			img, look, err := RenderFITSLook(path, 0, stretch, finished)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := OpenRows(path, stretch, look)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]byte, 300*170*rows.Bytes)
			for y := 0; y < 170; y += 64 {
				n := min(64, 170-y)
				if err := rows.Read(y, n, got[y*300*rows.Bytes:]); err != nil {
					t.Fatal(err)
				}
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			var want []byte
			switch m := img.(type) {
			case *image.Gray:
				want = m.Pix
			case *image.RGBA:
				want = m.Pix
			}
			if len(want) != len(got) {
				t.Fatalf("%d planes: %d bytes, want %d", nch, len(got), len(want))
			}
			for i := range want {
				// Small previews are stretched per pixel, rows through a table.
				if d := int(want[i]) - int(got[i]); d < -1 || d > 1 {
					t.Fatalf("%d planes, stretch %d, byte %d: %d, want %d", nch, stretch, i, got[i], want[i])
				}
			}
		}
	}
}

func TestOpenRowsRefusesAnotherLook(t *testing.T) {
	path := writeBandsFITS(t, 30, 20, 3)
	if _, err := OpenRows(path, 0, Look{}); err == nil {
		t.Error("an empty look was accepted")
	}
	mono := Look{Scale: 1, Stats: make([]ChannelStats, 1), Gains: []float64{1}}
	if _, err := OpenRows(path, 0, mono); err == nil {
		t.Error("a mono look was accepted for a colour image")
	}
}

func TestOpenRasterRows(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 50, 40))
	for i := range src.Pix {
		src.Pix[i] = uint8(i * 7)
		if i%4 == 3 {
			src.Pix[i] = 255
		}
	}
	path := filepath.Join(t.TempDir(), "a.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, src); err != nil {
		t.Fatal(err)
	}
	f.Close()
	rows, err := OpenRasterRows(path)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := make([]byte, 10*50*4)
	if err := rows.Read(30, 10, got); err != nil {
		t.Fatal(err)
	}
	for i, v := range got {
		if v != src.Pix[30*50*4+i] {
			t.Fatalf("byte %d: %d, want %d", i, v, src.Pix[30*50*4+i])
		}
	}
	if w, h, err := FullSize(path, true); err != nil || w != 50 || h != 40 {
		t.Errorf("FullSize = %d×%d, %v", w, h, err)
	}
}
