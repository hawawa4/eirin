//go:build server

package app

import (
	"cmp"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/hawawa4/eirin/internal/gallery"
	"github.com/hawawa4/eirin/internal/indexer"
	"github.com/hawawa4/eirin/internal/linkedimg"
	"github.com/hawawa4/eirin/internal/previews"
	"github.com/hawawa4/eirin/internal/store"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// The server build is a public gallery, not a copy of the app. It binds this
// service to Wails *instead of* App, so everything App can do (library
// listings, file paths, settings, …) doesn't exist on the wire. Visitors only
// ever see GalleryInfo: final images under opaque ids (see gallery.PublicPath),
// never their real paths or file names.

// GalleryImage is one picture of the gallery, as visitors see it.
type GalleryImage struct {
	// Path is the opaque id of the picture itself (what links and the Sky
	// Atlas key it by).
	Path string `json:"path"`
	// ImgPath and HQPath are the opaque ids of the picture's files, as the
	// preview route's path: the PNG/JPEG/TIFF export (shown by default) and the
	// processed FITS ("high quality"). Either is empty when the picture has no
	// such file; at least one is set.
	ImgPath string `json:"imgPath,omitempty"`
	HQPath  string `json:"hqPath,omitempty"`
	// Title is the object's name.
	Title string `json:"title"`
	gallery.Details

	// Plate solution; Solved is false when the picture has none (it can't be
	// placed on the Sky Atlas).
	Solved     bool    `json:"solved"`
	RA         float64 `json:"ra"`
	Dec        float64 `json:"dec"`
	PixelScale float64 `json:"pixelScale"` // arcsec/pixel
	Rotation   float64 `json:"rotation"`   // degrees, north through east
}

// GalleryInfo is everything the gallery's page needs, in one reply.
type GalleryInfo struct {
	gallery.Config
	// Loaded is false until a library snapshot has been read.
	Loaded bool `json:"loaded"`
	// Images are the pictures, each once: its export and its processed FITS
	// are two files of one picture (internal/linkedimg).
	Images []GalleryImage `json:"images"`
	// Sky are the Images that are plate-solved, for the Sky Atlas.
	Sky []GalleryImage `json:"sky"`
}

// galleryState is the gallery built from one snapshot; immutable once built.
type galleryState struct {
	info  GalleryInfo
	index *gallery.Index
	// universe is the Universe view's targets, with opaque ids.
	universe []UniverseTarget
	// warm lists what to pre-render: every picture a visitor can open.
	warm []previews.Request
}

// gallerySide is the server's gallery: its configuration and the state of the
// snapshot loaded last.
type gallerySide struct {
	cfg   gallery.Config
	state atomic.Pointer[galleryState]
}

// loadGalleryConfig reads the gallery's configuration; the JSON file defaults
// to gallery.json next to the server's database (the /data volume).
func (a *App) loadGalleryConfig(dbPath string) error {
	cfg, err := gallery.Load(os.Getenv, filepath.Join(filepath.Dir(dbPath), "gallery.json"))
	if err != nil {
		return err
	}
	a.snapshots.gallery.cfg = cfg
	slog.Info("gallery: configured", "title", cfg.Title, "view", cfg.View, "theme", cfg.Theme)
	return nil
}

// refreshGallery rebuilds the gallery from a newly loaded snapshot.
func (a *App) refreshGallery(st *store.Store) {
	frames, err := st.GetAllFramesUnder(st.Load().RootFolder)
	if err != nil {
		slog.Error("gallery: reading the snapshot", "err", err)
		return
	}
	links, err := st.GetImageLinks()
	if err != nil {
		slog.Warn("gallery: reading image links", "err", err)
	}
	dists, err := st.GetObjectDistances()
	if err != nil {
		slog.Warn("gallery: reading object distances", "err", err)
	}
	state := buildGallery(a.snapshots.gallery.cfg, frames, links, dists)
	a.snapshots.gallery.state.Store(state)
	if len(state.info.Images) == 0 {
		slog.Warn("gallery: no pictures to show; mark processed images as public in the desktop app's Library (Public button, or the p key) and let the snapshot republish")
		return
	}
	slog.Info("gallery: pictures loaded", "count", len(state.info.Images))
}

// buildGallery picks the pictures to show out of a snapshot's frames; dists
// are the user's object distances, for the Universe view.
func buildGallery(cfg gallery.Config, frames []store.Frame, links map[string]string, dists map[string]float64) *galleryState {
	// Only files marked public are paired: a picture never brings along a
	// file the user didn't mark (the snapshot is pruned the same way).
	var marked []store.Frame
	for _, f := range frames {
		if f.Public {
			marked = append(marked, f)
		}
	}
	shown := linkedimg.Build(marked, links)
	images := toGalleryImages(shown)
	var sky []GalleryImage
	for _, img := range images {
		if img.Solved {
			sky = append(sky, img)
		}
	}

	// Every file a visitor can reach is in the index (and nothing else is).
	var reals []string
	var warm []previews.Request
	for _, p := range shown {
		for _, f := range p.Files() {
			reals = append(reals, f.NasPath)
			// Finished pictures are shown as they are: stretch 0, as in
			// stretchFor (frontend/src/lib/images.ts).
			warm = append(warm, previews.Request{Path: f.NasPath, Raster: indexer.IsRasterFile(f.NasPath)})
		}
	}

	return &galleryState{
		info: GalleryInfo{
			Config: cfg,
			Loaded: true,
			Images: images,
			Sky:    sky,
		},
		index:    gallery.NewIndex(reals),
		universe: buildUniverse(shown, dists, nil, gallery.PublicPath, false),
		warm:     warm,
	}
}

func toGalleryImages(pics []linkedimg.Picture) []GalleryImage {
	out := make([]GalleryImage, 0, len(pics))
	for _, p := range pics {
		f := p.Primary()
		img := GalleryImage{
			Path:       gallery.PublicPath(f.NasPath),
			Title:      strings.TrimSpace(f.Object),
			Details:    gallery.Describe(filepath.Base(f.NasPath), f.Telescope, f.Filter, f.DateObs, f.ExpTime),
			RA:         derefFloat(f.RA),
			Dec:        derefFloat(f.Dec),
			PixelScale: derefFloat(f.PixelScale),
			Rotation:   derefFloat(f.Rotation),
		}
		if p.Img != nil {
			img.ImgPath = gallery.PublicPath(p.Img.NasPath)
		}
		if p.Proc != nil {
			img.HQPath = gallery.PublicPath(p.Proc.NasPath)
		}
		if img.Title == "" {
			img.Title = "Untitled"
		}
		img.Solved = img.RA != 0 && img.PixelScale != 0
		out = append(out, img)
	}
	slices.SortFunc(out, func(a, b GalleryImage) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)),
			strings.Compare(a.Date, b.Date),
			strings.Compare(a.Path, b.Path),
		)
	})
	return out
}

// publicToReal maps an opaque id to the library file behind it. Real paths
// are refused: visitors only know ids.
func (a *App) publicToReal(public string) (string, bool) {
	st := a.snapshots.gallery.state.Load()
	if st == nil {
		return "", false
	}
	return st.index.Real(public)
}

// Gallery is the one service the server build binds to Wails.
type Gallery struct {
	app *App
}

// NewGallery returns the gallery service of a.
func NewGallery(a *App) *Gallery { return &Gallery{app: a} }

// ServiceStartup and ServiceShutdown run the app's own lifecycle: Wails only
// calls them on the services it was given.
func (g *Gallery) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	return g.app.ServiceStartup(ctx, options)
}

func (g *Gallery) ServiceShutdown() error { return g.app.ServiceShutdown() }

// GetGallery returns the gallery: its title and texts, and its pictures.
func (g *Gallery) GetGallery() GalleryInfo {
	if st := g.app.snapshots.gallery.state.Load(); st != nil {
		return st.info
	}
	return GalleryInfo{Config: g.app.snapshots.gallery.cfg}
}

// GetUniverse returns the pictures grouped into targets for the Universe
// view, under opaque ids and without file names or integration times.
func (g *Gallery) GetUniverse() []UniverseTarget {
	if st := g.app.snapshots.gallery.state.Load(); st != nil {
		return st.universe
	}
	return nil
}

// GetCatalog returns the star catalog for the Sky Atlas's labels.
func (g *Gallery) GetCatalog() []CatalogObject { return g.app.GetCatalog() }

// GetImageSizes returns the pixel size of pictures by opaque id (the Sky
// Atlas needs it to outline each picture on the sky). Unknown ids are left out.
func (g *Gallery) GetImageSizes(paths []string) map[string]AtlasFrameSize {
	publicOf := make(map[string]string, len(paths)) // real → public
	reals := make([]string, 0, len(paths))
	for _, p := range paths {
		if real, ok := g.app.publicToReal(p); ok {
			publicOf[real] = p
			reals = append(reals, real)
		}
	}
	out := make(map[string]AtlasFrameSize, len(reals))
	for real, sz := range g.app.GetAtlasFrameSizes(reals) {
		out[publicOf[real]] = sz
	}
	return out
}
