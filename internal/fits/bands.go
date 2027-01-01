package fits

import (
	"bufio"
	"fmt"
	"image"
	"image/draw"
	"io"
	"math"
	"os"
	"sync"
)

// ── Images too big to hold in memory ─────────────────────────────────────────
//
// A mosaic of 20000×20000 colour pixels is 5 GB as float32. Its preview is
// shrunk while the file is read, and its full-size pixels are only ever read
// a band of rows at a time (OpenRows).

// planes is the number of image planes (1 for a 2D image).
func (ph *primaryHeader) planes() int {
	if len(ph.axes) < 3 {
		return 1
	}
	return max(1, ph.axes[2])
}

// section returns a reader over n values of the data unit, from value first.
func (ph *primaryHeader) section(f io.ReaderAt, first, n int) io.Reader {
	size := int64(max(ph.bitpix, -ph.bitpix) / 8)
	return io.NewSectionReader(f, ph.dataOffset+int64(first)*size, int64(n)*size)
}

// readShrunk reads every plane of path shrunk to outW×outH, holding only a few
// rows of the original: the same result as readPixels and downsampleArea.
func readShrunk(path string, ph *primaryHeader, outW, outH int) ([][]float32, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	channels := make([][]float32, ph.planes())
	errs := make([]error, len(channels))
	var wg sync.WaitGroup
	for c := range channels {
		wg.Go(func() { channels[c], errs[c] = readPlaneShrunk(f, ph, c, outW, outH) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("read pixels of %s: %w", path, err)
		}
	}
	return channels, nil
}

func readPlaneShrunk(f io.ReaderAt, ph *primaryHeader, c, outW, outH int) ([]float32, error) {
	w, h := ph.axes[0], ph.axes[1]
	bscale, bzero := cardF64(ph.hdr, 1, "BSCALE"), cardF64(ph.hdr, 0, "BZERO")
	r := bufio.NewReaderSize(ph.section(f, c*w*h, w*h), 1<<20)
	out := make([]float32, outW*outH)
	sums := make([]float64, outW)
	row := make([]float32, w)
	for oy := range outH {
		// The same bounds as downsampleArea; as outH <= h, each output row
		// starts where the one before ended.
		y0, y1 := oy*h/outH, (oy+1)*h/outH
		clear(sums)
		for range y1 - y0 {
			if err := decodePixelsInto(r, ph.bitpix, row, bscale, bzero); err != nil {
				return nil, err
			}
			for ox := range sums {
				for _, v := range row[ox*w/outW : (ox+1)*w/outW] {
					sums[ox] += float64(v)
				}
			}
		}
		for ox, sum := range sums {
			n := (y1 - y0) * ((ox+1)*w/outW - ox*w/outW)
			out[oy*outW+ox] = float32(sum / float64(n))
		}
	}
	return out, nil
}

// Look is how a FITS image's values become 8-bit ones: the range and
// statistics found on its preview. The full-size pixels get the same look, so
// nothing changes but the sharpness when zooming in.
type Look struct {
	Lo    float64        `json:"lo"`
	Scale float64        `json:"scale"`
	Stats []ChannelStats `json:"stats"`
	Gains []float64      `json:"gains"`
	// Stored: the values are the file's own, as for a finished picture. Shown
	// linearly they stay untouched: no white point of their own (one that suits
	// the balanced sky can be far above what the picture reaches) and no black
	// point, so it looks as in Siril and in its exports.
	Stored bool `json:"stored,omitempty"`
}

// stretch returns the stretch for level.
func (l Look) stretch(level int) stretchParams {
	if l.Stored && level <= 0 {
		return asStored(len(l.Stats))
	}
	return linkedStretch(l.Stats, l.Gains, level)
}

// Valid reports whether l is a usable look (the zero value isn't).
func (l Look) Valid() bool {
	return l.Scale > 0 && !math.IsInf(l.Scale, 0) && !math.IsNaN(l.Lo) && !math.IsInf(l.Lo, 0) &&
		len(l.Stats) > 0 && len(l.Stats) == len(l.Gains)
}

// FITSLook works out the look of the FITS image at path, as a preview at most
// maxSize pixels on its longest side gets it (finished: see RenderFITSLook).
func FITSLook(path string, maxSize int, finished bool) (Look, error) {
	pi, err := loadPreviewImage(path, maxSize, finished)
	if err != nil {
		return Look{}, err
	}
	return pi.look(), nil
}

// FullSize returns the size of the image at path as it is shown (a raw sub:
// debayered), before any cap, from its header alone where possible.
func FullSize(path string, raster bool) (w, h int, err error) {
	if raster {
		return RasterSize(path)
	}
	ph, err := readPrimaryHeader(path)
	if err != nil {
		return 0, 0, err
	}
	if len(ph.axes) < 2 {
		return 0, 0, fmt.Errorf("not a 2D image")
	}
	if isRawSub(ph) {
		return ph.axes[0] / 2, ph.axes[1] / 2, nil
	}
	return ph.axes[0], ph.axes[1], nil
}

// Rows gives the full-size 8-bit pixels of an image, top row first, a band at
// a time.
type Rows struct {
	Width, Height int
	// Bytes per pixel: 1 (grey) or 4 (RGBA).
	Bytes int
	read  func(y, n int, dst []byte) error
	close func() error
}

// Read fills dst with n rows from row y, Width×Bytes each, without padding.
func (r *Rows) Read(y, n int, dst []byte) error { return r.read(y, n, dst) }

// Close releases the file.
func (r *Rows) Close() error {
	if r.close == nil {
		return nil
	}
	return r.close()
}

// OpenRows opens the FITS image at path (not a raw sub) for reading at full
// size, stretched at stretchLevel with the look of its preview.
func OpenRows(path string, stretchLevel int, look Look) (*Rows, error) {
	ph, err := readPrimaryHeader(path)
	if err != nil {
		return nil, err
	}
	if len(ph.axes) < 2 || isRawSub(ph) {
		return nil, fmt.Errorf("%s: only finished images can be read in rows", path)
	}
	if !look.Valid() || len(look.Stats) != ph.planes() {
		return nil, fmt.Errorf("%s: the look doesn't fit the image", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	w, h := ph.axes[0], ph.axes[1]
	bscale, bzero := cardF64(ph.hdr, 1, "BSCALE"), cardF64(ph.hdr, 0, "BZERO")
	params := look.stretch(stretchLevel)
	shown, bytes := 1, 1
	if ph.planes() >= 3 {
		shown, bytes = 3, 4
	}
	tables := make([][]uint8, shown)
	for c := range tables {
		tables[c] = params.table(c)
	}
	lo, inv := float32(look.Lo), float32(1/look.Scale)

	readPlane := func(c, y, n int, dst []byte) error {
		values := make([]float32, n*w)
		// Rows are bottom-up in the file: the band's last row comes first.
		first := c*w*h + (h-y-n)*w
		if err := decodePixelsInto(ph.section(f, first, len(values)), ph.bitpix, values, bscale, bzero); err != nil {
			return fmt.Errorf("read pixels of %s: %w", path, err)
		}
		table := tables[c]
		for r := range n {
			src := values[(n-1-r)*w : (n-r)*w]
			o := r*w*bytes + c
			for _, v := range src {
				x := (v - lo) * inv
				if !(x > 0) { // negative or NaN
					x = 0
				} else if x > 1 {
					x = 1
				}
				dst[o] = table[int(x*(stretchLUTSize-1)+0.5)]
				o += bytes
			}
		}
		return nil
	}
	return &Rows{Width: w, Height: h, Bytes: bytes, close: f.Close, read: func(y, n int, dst []byte) error {
		errs := make([]error, shown)
		var wg sync.WaitGroup
		for c := range shown {
			wg.Go(func() { errs[c] = readPlane(c, y, n, dst) })
		}
		if bytes == 4 {
			for i := 3; i < n*w*4; i += 4 {
				dst[i] = 255
			}
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				return err
			}
		}
		return nil
	}}, nil
}

// OpenRasterRows is OpenRows for a PNG, JPEG or TIFF. These can only be
// decoded whole, but only the bands are converted to 8-bit RGBA.
func OpenRasterRows(path string) (*Rows, error) {
	img, err := decodeImage(path)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	r := &Rows{Width: b.Dx(), Height: b.Dy(), Bytes: 4}
	band := func(n int) image.Rectangle { return image.Rect(0, 0, r.Width, n) }
	if _, ok := img.(*image.Gray); ok {
		r.Bytes = 1
		r.read = func(y, n int, dst []byte) error {
			out := &image.Gray{Pix: dst, Stride: r.Width, Rect: band(n)}
			draw.Draw(out, out.Rect, img, b.Min.Add(image.Pt(0, y)), draw.Src)
			return nil
		}
		return r, nil
	}
	r.read = func(y, n int, dst []byte) error {
		out := &image.RGBA{Pix: dst, Stride: r.Width * 4, Rect: band(n)}
		draw.Draw(out, out.Rect, img, b.Min.Add(image.Pt(0, y)), draw.Src)
		return nil
	}
	return r, nil
}
