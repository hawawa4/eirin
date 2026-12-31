package app

import (
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/hawawa4/eirin/internal/catalog"
	"github.com/hawawa4/eirin/internal/fits"
	"github.com/hawawa4/eirin/internal/indexer"
)

// AtlasIndexEntry holds the DB-resident data for a single stacked/processed
// frame. Width and Height are NOT included — they require a FITS read and are
// fetched lazily via GetAtlasFrameSizes when the frame is visible in the viewport.
type AtlasIndexEntry struct {
	NasPath    string  `json:"nasPath"`
	Name       string  `json:"name"`
	Object     string  `json:"object"`
	FrameType  string  `json:"frameType"`
	RA         float64 `json:"ra"`
	Dec        float64 `json:"dec"`
	PixelScale float64 `json:"pixelScale"` // arcsec/pixel
	Rotation   float64 `json:"rotation"`   // degrees (N through E)
	Telescope  string  `json:"telescope"`  // FITS TELESCOP (may carry a Seestar serial suffix)
	// ImgPath and HQPath are the picture's PNG/JPEG/TIFF export and processed
	// FITS ("" when it has none). NasPath is the one that carries the WCS (the
	// FITS, else the export): what its size is read from.
	ImgPath string `json:"imgPath"`
	HQPath  string `json:"hqPath"`
	// Date, Subs, SubExposure and Exposure are when it was taken and for how
	// long, as in gallery.Details.
	Date        string  `json:"date"`
	Subs        int     `json:"subs"`
	SubExposure float64 `json:"subExposure"`
	Exposure    float64 `json:"exposure"`
}

// AtlasFrameSize holds the pixel dimensions read from a FITS header.
// Fetched lazily by the frontend when a frame enters the viewport at sufficient zoom.
type AtlasFrameSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// CatalogObject is a catalog entry exposed to the frontend for the Sky Atlas overlay.
type CatalogObject struct {
	RA   float64 `json:"ra"`
	Dec  float64 `json:"dec"`
	Name string  `json:"name"`
	Type string  `json:"type"`
	Mag  float64 `json:"mag"`
}

// GetCatalog returns all catalog objects (stars and DSOs) for the Sky Atlas star layer.
func (a *App) GetCatalog() []CatalogObject {
	entries := catalog.AllEntries()
	out := make([]CatalogObject, len(entries))
	for i, e := range entries {
		out[i] = CatalogObject{RA: e.RA, Dec: e.Dec, Name: e.Name, Type: e.Type, Mag: e.Mag}
	}
	return out
}

// GetAtlasIndex returns the public pictures under rootPath that have WCS
// coordinates stored in the DB, one entry per picture (its FITS and its export
// are one entry: see GetPictures). No FITS files are read — this is a fast
// DB-only query that returns immediately even for large libraries. Light
// frames and unmarked images are never included in the Atlas.
func (a *App) GetAtlasIndex(rootPath string) []AtlasIndexEntry {
	pics, err := a.finalPictures(rootPath)
	if err != nil {
		slog.Error("atlas: get index", "err", err)
		return nil
	}

	var out []AtlasIndexEntry
	for _, p := range pics {
		if !p.Public() {
			continue // the Atlas only shows images marked public
		}
		f := p.Primary()
		ra := derefFloat(f.RA)
		dec := derefFloat(f.Dec)
		scale := derefFloat(f.PixelScale)
		rot := derefFloat(f.Rotation)
		if ra == 0 || scale == 0 {
			continue // no WCS in DB yet; user needs to re-index
		}
		lf := pictureFrame(p)
		d := describePicture(f)
		out = append(out, AtlasIndexEntry{
			NasPath:    f.NasPath,
			Name:       filepath.Base(f.NasPath),
			Object:     f.Object,
			FrameType:  f.FrameType,
			RA:         ra,
			Dec:        dec,
			PixelScale: scale,
			Rotation:   rot,
			Telescope:  f.Telescope,
			ImgPath:    lf.ImgPath,
			HQPath:     lf.HQPath,

			Date:        d.Date,
			Subs:        d.Subs,
			SubExposure: d.SubExp,
			Exposure:    d.Exposure,
		})
	}
	return out
}

// GetAtlasFrameSizes reads the pixel dimensions of several files at once
// (one round trip for the server viewer), a few in parallel. Files that
// can't be read are left out of the result. For FITS only the header is
// read; for PNG/JPEG/TIFF just the image size.
func (a *App) GetAtlasFrameSizes(nasPaths []string) map[string]AtlasFrameSize {
	const workers = 8
	out := make(map[string]AtlasFrameSize, len(nasPaths))
	var mu sync.Mutex
	jobs := make(chan string)
	var wg sync.WaitGroup
	for range min(workers, len(nasPaths)) {
		wg.Go(func() {
			for p := range jobs {
				sz, err := a.atlasFrameSize(p)
				if err != nil {
					continue
				}
				mu.Lock()
				out[p] = sz
				mu.Unlock()
			}
		})
	}
	for _, p := range nasPaths {
		jobs <- p
	}
	close(jobs)
	wg.Wait()
	return out
}

func (a *App) atlasFrameSize(nasPath string) (AtlasFrameSize, error) {
	if err := a.checkServable(nasPath); err != nil {
		return AtlasFrameSize{}, err
	}
	if indexer.IsRasterFile(nasPath) {
		w, h, err := fits.RasterSize(nasPath)
		if err != nil {
			return AtlasFrameSize{}, err
		}
		return AtlasFrameSize{Width: w, Height: h}, nil
	}
	hdr, err := fits.ReadFITSHeader(nasPath)
	if err != nil {
		return AtlasFrameSize{}, err
	}
	return AtlasFrameSize{Width: hdr.Width, Height: hdr.Height}, nil
}
