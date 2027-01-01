package previews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/hawawa4/eirin/internal/fits"
)

const (
	tileIndexFile = "tiles.json"
	tilePackFile  = "tiles.bin"
)

// tileBytesPerPixel estimates a tile file from the picture's size, with room
// to spare (measured on a stretched mosaic, every level included: 0.73).
const tileBytesPerPixel = 0.9

// ErrNoTile means the tile asked for doesn't exist, or no longer: the picture
// changed, or its tiles were evicted. Ask Tiles again.
var ErrNoTile = errors.New("no such tile")

// TileInfo describes a picture's tiles.
type TileInfo struct {
	// Tiled is false when the picture has no tiles: its previews go up to its
	// full size already (or there is no disk cache to keep tiles in).
	Tiled bool `json:"tiled"`
	// Ready is false while the tiles are being made: ask again.
	Ready bool `json:"ready"`
	// Width and Height are the picture's full size.
	Width  int `json:"width"`
	Height int `json:"height"`
	Tile   int `json:"tile"`
	// Levels counts the zoom levels: 0 is the full size, each next one half.
	Levels int `json:"levels"`
	// Version names this version of the file; Tile requests carry it.
	Version string `json:"version"`
}

type tileJob struct {
	done chan struct{}
	err  error
}

// fullSize returns the uncapped size of r's picture.
func (s *Service) fullSize(key string, r Request) (meta, error) {
	s.mu.Lock()
	m, ok := s.sizes[key]
	s.mu.Unlock()
	if ok {
		return m, nil
	}
	w, h, err := fits.FullSize(r.Path, r.Raster)
	if err != nil {
		return meta{}, err
	}
	m = meta{Width: w, Height: h}
	s.mu.Lock()
	s.sizes[key] = m
	s.mu.Unlock()
	return m, nil
}

// tileBytes estimates the tile file of a picture of size m; 0 when it gets
// none: its preview is at full size. A picture whose tiles would fill the cache
// on their own has none either, or they would be evicted and made again without
// end.
func (s *Service) tileBytes(r Request, m meta) int64 {
	if s.disk == nil || m.long() <= r.maxSize() {
		return 0
	}
	n := int64(float64(m.Width) * float64(m.Height) * tileBytesPerPixel)
	if s.disk.maxBytes > 0 && n > s.disk.maxBytes/2 {
		return 0
	}
	return n
}

// Tiles describes the tiles of r's picture (r.Size is ignored), making them if
// needed. It waits for them as long as ctx allows, then answers that they
// aren't ready; the work goes on.
func (s *Service) Tiles(ctx context.Context, r Request) (TileInfo, error) {
	key, _, err := source(r)
	if err != nil {
		return TileInfo{}, err
	}
	m, err := s.fullSize(key, r)
	if err != nil {
		return TileInfo{}, err
	}
	info := TileInfo{Width: m.Width, Height: m.Height, Version: key}
	if s.tileBytes(r, m) == 0 {
		return info, nil
	}
	info.Tiled = true
	info.Tile = TileSize
	info.Levels = len(newTileIndex(m.Width, m.Height).Levels)
	if _, ok := s.tileIndex(key); ok {
		info.Ready = true
		return info, nil
	}
	j := s.startTileJob(key, r, true)
	select {
	case <-ctx.Done():
	case <-j.done:
		if j.err != nil {
			return TileInfo{}, j.err
		}
		info.Ready = true
	}
	return info, nil
}

// Tile returns one tile as a JPEG, from the version of r's file named by
// version (TileInfo.Version).
func (s *Service) Tile(r Request, version string, z, x, y int) ([]byte, error) {
	key, _, err := source(r)
	if err != nil {
		return nil, err
	}
	if key != version {
		return nil, ErrNoTile
	}
	ix, ok := s.tileIndex(key)
	if !ok {
		return nil, ErrNoTile
	}
	off, n, ok := ix.find(z, x, y)
	if !ok {
		return nil, ErrNoTile
	}
	f, err := os.Open(s.disk.path(key, tilePackFile))
	if err != nil {
		s.forgetTiles(key)
		return nil, ErrNoTile
	}
	defer f.Close()
	b := make([]byte, n)
	if _, err := f.ReadAt(b, off); err != nil {
		s.forgetTiles(key)
		return nil, fmt.Errorf("read tile: %w", err)
	}
	s.disk.touch(key)
	return b, nil
}

// tileIndex returns the index of key's tiles, when they are on disk.
func (s *Service) tileIndex(key string) (*tileIndex, bool) {
	if s.disk == nil {
		return nil, false
	}
	// Eviction removes the files, not what is remembered of them.
	if _, err := os.Stat(s.disk.path(key, tilePackFile)); err != nil {
		s.forgetTiles(key)
		return nil, false
	}
	s.mu.Lock()
	ix, ok := s.tiles[key]
	s.mu.Unlock()
	if ok {
		return ix, true
	}
	b, err := os.ReadFile(s.disk.path(key, tileIndexFile))
	if err != nil {
		return nil, false
	}
	if ix, ok = parseTileIndex(b); ok {
		s.mu.Lock()
		s.tiles[key] = ix
		s.mu.Unlock()
	}
	return ix, ok
}

func (s *Service) forgetTiles(key string) {
	s.mu.Lock()
	delete(s.tiles, key)
	s.mu.Unlock()
}

// startTileJob returns the running tile job for key, starting one if needed.
func (s *Service) startTileJob(key string, r Request, user bool) *tileJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j, ok := s.tileJobs[key]; ok {
		return j
	}
	j := &tileJob{done: make(chan struct{})}
	s.tileJobs[key] = j
	if user {
		s.userJobs.Add(1)
	}
	s.running.Add(1)
	s.disk.pin(key)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				j.err = fmt.Errorf("tiles of %s: %v", filepath.Base(r.Path), p)
			}
			s.mu.Lock()
			delete(s.tileJobs, key)
			s.mu.Unlock()
			close(j.done)
			if user {
				s.userJobs.Add(-1)
			}
			s.disk.unpin(key)
			s.disk.prune()
			s.running.Done()
		}()
		s.sem <- struct{}{}
		defer func() { <-s.sem }()
		j.err = s.makeTiles(key, r)
	}()
	return j
}

func (s *Service) makeTiles(key string, r Request) error {
	start := time.Now()
	rows, err := s.openRows(key, r)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ix *tileIndex
	err = s.disk.writeFrom(key, tilePackFile, func(w io.Writer) error {
		ix, err = writeTiles(rows, w)
		return err
	})
	if err != nil {
		return err
	}
	b, err := json.Marshal(ix)
	if err != nil {
		return err
	}
	if err := s.disk.write(key, tileIndexFile, b); err != nil {
		return err
	}
	s.mu.Lock()
	s.tiles[key] = ix
	s.mu.Unlock()
	slog.Info("previews: tiled", "path", r.Path,
		"size", fmt.Sprintf("%dx%d", ix.Width, ix.Height), "took", time.Since(start).Round(time.Millisecond))
	return nil
}

// openRows opens r's picture at full size, with the look of its preview.
func (s *Service) openRows(key string, r Request) (*fits.Rows, error) {
	if r.Raster {
		return fits.OpenRasterRows(r.Path)
	}
	if m, ok := s.meta(key); ok && m.Look != nil && m.Look.Valid() {
		return fits.OpenRows(r.Path, r.Stretch, *m.Look)
	}
	look, err := fits.FITSLook(r.Path, r.maxSize(), r.finished()) // previewed by an older version, or never
	if err != nil {
		return nil, err
	}
	return fits.OpenRows(r.Path, r.Stretch, look)
}
