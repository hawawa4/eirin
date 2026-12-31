package previews

import (
	"encoding/json"
	"fmt"
	"image"
	"io"
	"runtime"
	"sync"

	"github.com/hawawa4/eirin/internal/fits"
)

// ── Tile pyramid ─────────────────────────────────────────────────────────────
//
// Pictures larger than a preview can be (fits.MaxRenderSize) are also cut into
// tiles, so a viewer zoomed in fetches only what is on screen. Zoom level 0 is
// the full size and each next one half of it, down to the last that is still
// sharper than the largest shrunk preview. All tiles go into one file, with an
// index of where each starts.

// TileSize is the side of a tile in pixels (the last ones of a row or column
// are smaller).
const TileSize = 512

// tileIndex describes a tile file. Levels[z].Off/Len locate tile (x, y) at
// y*Cols+x.
type tileIndex struct {
	Width  int         `json:"width"`
	Height int         `json:"height"`
	Tile   int         `json:"tile"`
	Levels []tileLevel `json:"levels"`
}

type tileLevel struct {
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Cols   int     `json:"cols"`
	Rows   int     `json:"rows"`
	Off    []int64 `json:"off"`
	Len    []int   `json:"len"`
}

// find returns where tile (x, y) of level z is in the file.
func (ix *tileIndex) find(z, x, y int) (off int64, length int, ok bool) {
	if z < 0 || z >= len(ix.Levels) {
		return 0, 0, false
	}
	l := &ix.Levels[z]
	if x < 0 || x >= l.Cols || y < 0 || y >= l.Rows {
		return 0, 0, false
	}
	i := y*l.Cols + x
	return l.Off[i], l.Len[i], true
}

func parseTileIndex(b []byte) (*tileIndex, bool) {
	var ix tileIndex
	if json.Unmarshal(b, &ix) != nil || ix.Tile != TileSize || len(ix.Levels) == 0 {
		return nil, false
	}
	for _, l := range ix.Levels {
		if n := l.Cols * l.Rows; n <= 0 || len(l.Off) != n || len(l.Len) != n {
			return nil, false
		}
	}
	return &ix, true
}

// newTileIndex lays out the levels of a w×h picture, without any tile yet.
func newTileIndex(w, h int) *tileIndex {
	ix := &tileIndex{Width: w, Height: h, Tile: TileSize}
	largest := Levels[len(Levels)-1]
	for lw, lh := w, h; len(ix.Levels) == 0 || max(lw, lh) > largest; lw, lh = (lw+1)/2, (lh+1)/2 {
		cols, rows := (lw+TileSize-1)/TileSize, (lh+TileSize-1)/TileSize
		ix.Levels = append(ix.Levels, tileLevel{
			Width: lw, Height: lh, Cols: cols, Rows: rows,
			Off: make([]int64, cols*rows), Len: make([]int, cols*rows),
		})
	}
	return ix
}

// cutter turns the rows of a picture into a tile file, holding one row of
// tiles per level.
type cutter struct {
	ix    *tileIndex
	bytes int // per pixel
	out   io.Writer
	off   int64
	bands []band
}

// band collects the rows of a level's next row of tiles.
type band struct {
	pix  []byte
	rows int // filled so far
	done int // rows already cut
}

// writeTiles cuts rows into tiles written to out, and returns their index.
func writeTiles(rows *fits.Rows, out io.Writer) (*tileIndex, error) {
	c := &cutter{ix: newTileIndex(rows.Width, rows.Height), bytes: rows.Bytes, out: out}
	c.bands = make([]band, len(c.ix.Levels))
	for z, l := range c.ix.Levels {
		c.bands[z].pix = make([]byte, min(TileSize, l.Height)*l.Width*c.bytes)
	}
	// The next band is read while the last one is being cut.
	type read struct {
		pix []byte
		n   int
		err error
	}
	ahead := make(chan read)
	spare := make(chan []byte, 2)
	spare <- c.bands[0].pix
	spare <- make([]byte, len(c.bands[0].pix))
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		defer close(ahead)
		for y := 0; y < rows.Height; y += TileSize {
			var pix []byte
			select {
			case pix = <-spare:
			case <-stop:
				return
			}
			n := min(TileSize, rows.Height-y)
			err := rows.Read(y, n, pix[:n*rows.Width*rows.Bytes])
			select {
			case ahead <- read{pix, n, err}:
			case <-stop:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for r := range ahead {
		if r.err != nil {
			return nil, r.err
		}
		c.bands[0].pix, c.bands[0].rows = r.pix, r.n
		if err := c.flush(0); err != nil {
			return nil, err
		}
		spare <- r.pix
	}
	return c.ix, nil
}

// flush cuts level z's band into tiles and passes it on, halved, to the next.
func (c *cutter) flush(z int) error {
	b, l := &c.bands[z], &c.ix.Levels[z]
	if err := c.cut(b, l); err != nil {
		return err
	}
	b.done += b.rows
	last := b.done >= l.Height
	if z+1 < len(c.bands) {
		next, nl := &c.bands[z+1], &c.ix.Levels[z+1]
		halve(b.pix, l.Width, b.rows, next.pix[next.rows*nl.Width*c.bytes:], nl.Width, c.bytes)
		next.rows += (b.rows + 1) / 2
		if next.rows >= TileSize || last {
			if err := c.flush(z + 1); err != nil {
				return err
			}
		}
	}
	b.rows = 0
	return nil
}

// cut encodes one row of tiles, in parallel, and writes them in order.
func (c *cutter) cut(b *band, l *tileLevel) error {
	row := b.done / TileSize
	tiles := make([][]byte, l.Cols)
	errs := make([]error, l.Cols)
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(l.Cols, max(1, runtime.GOMAXPROCS(0)/2)) {
		wg.Go(func() {
			for x := range next {
				tiles[x], errs[x] = fits.EncodeJPEG(c.view(b, l, x), jpegQuality)
			}
		})
	}
	for x := range l.Cols {
		next <- x
	}
	close(next)
	wg.Wait()
	for x, data := range tiles {
		if errs[x] != nil {
			return errs[x]
		}
		if _, err := c.out.Write(data); err != nil {
			return fmt.Errorf("write tiles: %w", err)
		}
		i := row*l.Cols + x
		l.Off[i], l.Len[i] = c.off, len(data)
		c.off += int64(len(data))
	}
	return nil
}

// view is tile x of a band, sharing its pixels.
func (c *cutter) view(b *band, l *tileLevel, x int) image.Image {
	w := min(TileSize, l.Width-x*TileSize)
	stride := l.Width * c.bytes
	pix := b.pix[x*TileSize*c.bytes : (b.rows-1)*stride+(x*TileSize+w)*c.bytes]
	if c.bytes == 1 {
		return &image.Gray{Pix: pix, Stride: stride, Rect: image.Rect(0, 0, w, b.rows)}
	}
	return &image.RGBA{Pix: pix, Stride: stride, Rect: image.Rect(0, 0, w, b.rows)}
}

// halve averages each 2×2 block of a w×h image without padding into dst, dw =
// ceil(w/2) wide. Blocks cut off at the edges average what they have.
func halve(src []byte, w, h int, dst []byte, dw, bpp int) {
	stride := w * bpp
	var wg sync.WaitGroup
	const chunk = 64 // output rows per goroutine
	for from := 0; from < (h+1)/2; from += chunk {
		wg.Go(func() {
			for y := from; y < min(from+chunk, (h+1)/2); y++ {
				a := src[2*y*stride : (2*y+1)*stride]
				b := a
				if 2*y+1 < h {
					b = src[(2*y+1)*stride : (2*y+2)*stride]
				}
				out := dst[y*dw*bpp : (y+1)*dw*bpp]
				for x := range dw {
					l := 2 * x * bpp
					r := min(2*x+1, w-1) * bpp
					for c := range bpp {
						sum := int(a[l+c]) + int(a[r+c]) + int(b[l+c]) + int(b[r+c])
						out[x*bpp+c] = uint8((sum + 2) / 4)
					}
				}
			}
		})
	}
	wg.Wait()
}
