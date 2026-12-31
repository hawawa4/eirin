package fits

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fitsio "codeberg.org/astrogo/fitsio"
)

// writeBayerSky writes a w×h GRBG raw sub of a vignetted sky with a strong
// colour cast (R:G:B = 300:600:200, like an unbalanced OSC camera) and a small
// white star in the last rows and columns (top-right once displayed), which
// sets the white point.
func writeBayerSky(t *testing.T, w, h int) string {
	t.Helper()
	sky := map[byte]float32{'R': 300, 'G': 600, 'B': 200}
	pattern := [2][2]byte{{'G', 'R'}, {'B', 'G'}} // GRBG
	data := make([]float32, w*h)
	for y := range h {
		for x := range w {
			dx := (float64(x) - float64(w)/2) / float64(w)
			dy := (float64(y) - float64(h)/2) / float64(h)
			vignette := float32(1 - 1.6*(dx*dx+dy*dy))
			data[y*w+x] = sky[pattern[y%2][x%2]] * vignette
			if x >= w-4 && y >= h-4 {
				data[y*w+x] = 20000
			}
		}
	}

	path := filepath.Join(t.TempDir(), "sky.fit")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ff, err := fitsio.Create(f)
	if err != nil {
		t.Fatal(err)
	}
	img := fitsio.NewImage(-32, []int{w, h})
	if err := img.Header().Append(fitsio.Card{Name: "BAYERPAT", Value: "GRBG"}); err != nil {
		t.Fatal(err)
	}
	if err := img.Write(&data); err != nil {
		t.Fatal(err)
	}
	if err := ff.Write(img); err != nil {
		t.Fatal(err)
	}
	if err := ff.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// decodeRaw splits EncodeRawPreview's output into its metadata and samples
// (as [0,1] floats).
func decodeRaw(t *testing.T, b []byte) (RawPreviewMeta, []float32) {
	t.Helper()
	n := int(binary.LittleEndian.Uint32(b))
	if (4+n)%4 != 0 {
		t.Fatalf("samples start at %d, not 4-aligned", 4+n)
	}
	var m RawPreviewMeta
	if err := json.Unmarshal(b[4:4+n], &m); err != nil {
		t.Fatal(err)
	}
	raw := b[4+n:]
	if len(raw) != m.Width*m.Height*m.Channels*2 {
		t.Fatalf("%d sample bytes for %dx%dx%d", len(raw), m.Width, m.Height, m.Channels)
	}
	px := make([]float32, len(raw)/2)
	for i := range px {
		px[i] = float32(binary.LittleEndian.Uint16(raw[i*2:])) / 65535
	}
	return m, px
}

func TestEncodeRawPreviewNeutralisesSkyCast(t *testing.T) {
	path := writeBayerSky(t, 512, 384)
	b, err := EncodeRawPreview(path, 2048, false)
	if err != nil {
		t.Fatal(err)
	}
	d, px := decodeRaw(t, b)
	if d.Channels != 3 || d.Width != 256 || d.Height != 192 {
		t.Fatalf("got %d channels %d×%d, want 3 channels 256×192", d.Channels, d.Width, d.Height)
	}
	for c, want := range []float64{2, 1, 3} { // brightest (green) background / each channel's
		if math.Abs(d.Balance[c]-want)/want > 0.05 {
			t.Errorf("balance[%d] = %f, want ≈ %f", c, d.Balance[c], want)
		}
	}

	if d.Header == nil || d.Header.Width != 512 || d.Header.Height != 384 {
		t.Errorf("header = %+v, want the file's 512×384", d.Header)
	}
	p := linkedStretch(d.Stats, d.Balance, 2)
	pixel := func(x, y int) [3]float64 {
		i := (y*d.Width + x) * 3
		return [3]float64{
			p.apply(0, float64(px[i])),
			p.apply(1, float64(px[i+1])),
			p.apply(2, float64(px[i+2])),
		}
	}
	// Displayed rows are top-down: the star is top-right, the tested corner bottom-left.
	centre, corner := pixel(128, 96), pixel(4, 180)
	for _, rgb := range [][3]float64{centre, corner} {
		spread := math.Max(rgb[0], math.Max(rgb[1], rgb[2])) - math.Min(rgb[0], math.Min(rgb[1], rgb[2]))
		if spread > 0.02 {
			t.Errorf("pixel %v is tinted (channel spread %f), want neutral grey", rgb, spread)
		}
	}
	if centre[1] <= corner[1] {
		t.Errorf("centre %f should be brighter than the vignetted corner %f", centre[1], corner[1])
	}
}

func TestGeneratePreviewJPEG(t *testing.T) {
	path := writeBayerSky(t, 64, 48)
	url, err := GeneratePreview(path, 16, 2)
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "data:image/jpeg;base64,"
	if !strings.HasPrefix(url, prefix) {
		t.Fatalf("not a JPEG data URL: %.40s", url)
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, prefix))
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Bounds().Dx(); got != 16 {
		t.Errorf("width = %d, want 16 (fitted to maxSize)", got)
	}
}

func TestRenderPreviewMatchesRawSize(t *testing.T) {
	path := writeBayerSky(t, 64, 48)
	p, err := RenderPreview(path, 20, 2)
	if err != nil {
		t.Fatal(err)
	}
	b, err := EncodeRawPreview(path, 20, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := decodeRaw(t, b)
	// Annotations are positioned from these sizes in both preview paths.
	if p.Width != raw.Width || p.Height != raw.Height {
		t.Errorf("RenderPreview size %dx%d, raw preview %dx%d", p.Width, p.Height, raw.Width, raw.Height)
	}
	url, err := GeneratePreview(path, 20, 2)
	if err != nil {
		t.Fatal(err)
	}
	if url != p.DataURL {
		t.Error("GeneratePreview and RenderPreview disagree")
	}
}

// writeRGB writes a w×h colour float FITS whose pixel (x, y) from the bottom
// has the values at(x, y).
func writeRGB(t *testing.T, w, h int, at func(x, y int) [3]float32) string {
	t.Helper()
	data := make([]float32, w*h*3)
	for y := range h {
		for x := range w {
			for c, v := range at(x, y) {
				data[c*w*h+y*w+x] = v
			}
		}
	}
	path := filepath.Join(t.TempDir(), "rgb.fit")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ff, err := fitsio.Create(f)
	if err != nil {
		t.Fatal(err)
	}
	img := fitsio.NewImage(-32, []int{w, h, 3})
	if err := img.Write(&data); err != nil {
		t.Fatal(err)
	}
	if err := ff.Write(img); err != nil {
		t.Fatal(err)
	}
	if err := ff.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// A finished picture whose sky has almost no blue: balancing it takes a gain
// of 16, which once set a white point 6.5× over the picture's own and showed
// it nearly black.
func TestFinishedPictureIsShownAsStored(t *testing.T) {
	const w, h = 100, 80
	at := func(x, y int) [3]float32 {
		if x >= 90 { // a bright part, blue included
			return [3]float32{0.7, 0.6, 0.5}
		}
		return [3]float32{0.031, 0.028, 0.0015}
	}
	path := writeRGB(t, w, h, at)

	img, look, err := RenderFITSLook(path, 0, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if !look.Stored {
		t.Error("the look isn't marked as stored")
	}
	for _, x := range []int{10, 95} {
		r, g, b, _ := img.At(x, 40).RGBA()
		want := at(x, 0)
		for c, got := range []uint32{r >> 8, g >> 8, b >> 8} {
			if w := toU8(float64(want[c])); int(got) != int(w) {
				t.Errorf("x=%d channel %d: %d, want %d", x, c, got, w)
			}
		}
	}

	raw, err := EncodeRawPreview(path, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	meta, px := decodeRaw(t, raw)
	if !meta.Stored {
		t.Error("the raw preview isn't marked as stored")
	}
	if got := px[95*3]; math.Abs(float64(got)-0.7) > 1e-4 {
		t.Errorf("raw sample %f, want the stored 0.7", got)
	}
}

func TestFinishedPictureOutsideZeroToOne(t *testing.T) {
	// Floats in ADU: their white has to be found.
	path := writeRGB(t, 100, 80, func(x, _ int) [3]float32 {
		v := float32(1000 + 100*x)
		return [3]float32{v, v, v}
	})
	img, look, err := RenderFITSLook(path, 0, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if look.Stored {
		t.Error("ADU values were taken as stored in 0–1")
	}
	if l, _, _, _ := img.At(5, 40).RGBA(); l>>8 > 200 {
		t.Errorf("the dark side is %d: everything is white", l>>8)
	}
}

func TestStoredRangeOfIntegers(t *testing.T) {
	header := func(bitpix int, cards ...fitsio.Card) *primaryHeader {
		hdr := fitsio.NewHeader(cards, fitsio.IMAGE_HDU, bitpix, nil)
		return &primaryHeader{hdr: hdr, bitpix: bitpix}
	}
	for _, tc := range []struct {
		name string
		ph   *primaryHeader
		want float64
	}{
		{"8-bit", header(8), 255},
		{"16-bit unsigned", header(16, fitsio.Card{Name: "BZERO", Value: 32768.0}), 65535},
		{"16-bit signed", header(16), 32767},
	} {
		if nr, ok := storedRange(tc.ph, nil); !ok || nr.lo != 0 || nr.scale != tc.want {
			t.Errorf("%s: %+v, %v; want white at %g", tc.name, nr, ok, tc.want)
		}
	}
}
