package previews

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hawawa4/eirin/internal/fits"
)

func decode(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestTilesCoverThePicture(t *testing.T) {
	const w, h = 8301, 1027 // odd, and one row of tiles more than two
	s := newService(t, t.TempDir(), 1<<30)
	r := Request{Path: writeFITS(t, t.TempDir(), w, h)}
	info, err := s.Tiles(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Tiled || !info.Ready || info.Width != w || info.Height != h || info.Levels != 2 {
		t.Fatalf("info = %+v", info)
	}
	for z, size := range [][2]int{{w, h}, {4151, 514}} {
		for y := 0; y*TileSize < size[1]; y++ {
			for x := 0; x*TileSize < size[0]; x++ {
				b, err := s.Tile(r, info.Version, z, x, y)
				if err != nil {
					t.Fatalf("tile %d/%d/%d: %v", z, x, y, err)
				}
				tile := decode(t, b)
				tw, th := min(TileSize, size[0]-x*TileSize), min(TileSize, size[1]-y*TileSize)
				if got := tile.Bounds().Size(); got != image.Pt(tw, th) {
					t.Fatalf("tile %d/%d/%d is %v, want %d×%d", z, x, y, got, tw, th)
				}
				// writeFITS draws a gradient along x: brightness follows it.
				full := float64((x*TileSize+tw/2)*(1<<z)) / w
				g, _, _, _ := tile.At(tw/2, th/2).RGBA()
				if d := float64(g>>8)/255 - full; d < -0.04 || d > 0.04 {
					t.Errorf("tile %d/%d/%d: brightness %.2f, want %.2f", z, x, y, float64(g>>8)/255, full)
				}
			}
		}
	}
	for _, bad := range [][3]int{{2, 0, 0}, {-1, 0, 0}, {0, 17, 0}, {0, 0, 3}, {0, -1, 0}} {
		if _, err := s.Tile(r, info.Version, bad[0], bad[1], bad[2]); !errors.Is(err, ErrNoTile) {
			t.Errorf("tile %v: %v, want ErrNoTile", bad, err)
		}
	}
}

// A tile shows the same pixels as the preview made from the whole image.
func TestTilesMatchThePreview(t *testing.T) {
	const w, h = 8400, 600
	path := writeFITS(t, t.TempDir(), w, h)
	s := newService(t, t.TempDir(), 1<<30)
	r := Request{Path: path, Stretch: 2}
	if _, err := s.Get(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	info, err := s.Tiles(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	native, err := fits.RenderFITS(path, r.maxSize(), 2)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Tile(r, info.Version, 0, 9, 0)
	if err != nil {
		t.Fatal(err)
	}
	tile := decode(t, b)
	for x := 0; x < TileSize; x += 37 {
		at := (9*TileSize + x) * native.Bounds().Dx() / w
		want, _, _, _ := native.At(at, 10).RGBA()
		got, _, _, _ := tile.At(x, 10).RGBA()
		if d := int(want>>8) - int(got>>8); d < -3 || d > 3 {
			t.Errorf("x=%d: %d, the preview has %d", x, got>>8, want>>8)
		}
	}
}

func TestTilesOnlyForVeryLargePictures(t *testing.T) {
	small := Request{Path: writeFITS(t, t.TempDir(), 900, 300)}
	big := Request{Path: writeFITS(t, t.TempDir(), 8400, 300)}
	// Over the largest level, so its preview no longer shows it all.
	medium := Request{Path: writeFITS(t, t.TempDir(), 4600, 300)}
	cases := []struct {
		name  string
		s     *Service
		r     Request
		tiled bool
	}{
		{"small", newService(t, t.TempDir(), 1<<30), small, false},
		{"medium", newService(t, t.TempDir(), 1<<30), medium, true},
		{"big", newService(t, t.TempDir(), 1<<30), big, true},
		{"no disk cache", newService(t, "", 0), big, false},
		{"cache too small", newService(t, t.TempDir(), 1<<20), big, false},
	}
	for _, c := range cases {
		info, err := c.s.Tiles(context.Background(), c.r)
		if err != nil || info.Tiled != c.tiled {
			t.Errorf("%s: tiled = %v (%v), want %v", c.name, info.Tiled, err, c.tiled)
		}
		if info.Width == 0 {
			t.Errorf("%s: no size", c.name)
		}
	}
}

// A large FITS is previewed at the largest level at most, whatever is asked
// for: rendering it bigger would hold hundreds of MB.
func TestPreviewOfALargeFITSIsCapped(t *testing.T) {
	s := newService(t, t.TempDir(), 1<<30)
	r := Request{Path: writeFITS(t, t.TempDir(), 8400, 600)}
	for _, size := range []int{Native, 4096, 8000} {
		r.Size = size
		img, err := s.Get(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		if got := decode(t, img.Data).Bounds().Dx(); got != 4096 {
			t.Errorf("size %d: %d px wide, want 4096", size, got)
		}
	}
}

func TestTilesAnswersBeforeTheyAreReady(t *testing.T) {
	s := newService(t, t.TempDir(), 1<<30)
	r := Request{Path: writeFITS(t, t.TempDir(), 8400, 300)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range renderSlots { // no render slot is free, so it can't finish
		s.sem <- struct{}{}
	}
	info, err := s.Tiles(ctx, r)
	if err != nil || !info.Tiled || info.Ready {
		t.Fatalf("info = %+v, %v; want tiled and not ready", info, err)
	}
	if _, err := s.Tile(r, info.Version, 0, 0, 0); !errors.Is(err, ErrNoTile) {
		t.Errorf("tile before they are ready: %v", err)
	}
	for range renderSlots {
		<-s.sem
	}
	if info, err = s.Tiles(context.Background(), r); err != nil || !info.Ready {
		t.Fatalf("then: %+v, %v", info, err)
	}
}

func TestTilesFollowTheFile(t *testing.T) {
	cache, dir := t.TempDir(), t.TempDir()
	r := Request{Path: writeFITS(t, dir, 8400, 300)}
	s := newService(t, cache, 1<<30)
	info, err := s.Tiles(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}

	// Another run finds them on disk, and still works once they are evicted.
	again := newService(t, cache, 1<<30)
	if _, err := again.Tile(r, info.Version, 1, 2, 0); err != nil {
		t.Errorf("after a restart: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(cache, info.Version)); err != nil {
		t.Fatal(err)
	}
	if _, err := again.Tile(r, info.Version, 1, 2, 0); !errors.Is(err, ErrNoTile) {
		t.Errorf("evicted: %v, want ErrNoTile", err)
	}
	if got, err := again.Tiles(context.Background(), r); err != nil || !got.Ready {
		t.Errorf("made again: %+v, %v", got, err)
	}

	// The file changes: its old version has no tiles any more.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(r.Path, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := again.Tile(r, info.Version, 1, 2, 0); !errors.Is(err, ErrNoTile) {
		t.Errorf("changed file: %v, want ErrNoTile", err)
	}
}

func TestWarmMakesTiles(t *testing.T) {
	s := newService(t, t.TempDir(), 1<<30)
	r := Request{Path: writeFITS(t, t.TempDir(), 8400, 300)}
	s.Warm(context.Background(), []Request{r})
	key, _, err := source(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.tileIndex(key); !ok {
		t.Error("no tiles after warming")
	}
}

func TestOpenDiskCacheDropsAbandonedFiles(t *testing.T) {
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, "k", tmpPrefix+"1"), filepath.Join(dir, "k", tmpPrefix+"2")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, make([]byte, 10), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * tmpStale)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	c, err := openDiskCache(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the abandoned file is still there")
	}
	if _, err := os.Stat(fresh); err != nil || c.total != 10 {
		t.Errorf("the file being written: %v, total %d", err, c.total)
	}
}
