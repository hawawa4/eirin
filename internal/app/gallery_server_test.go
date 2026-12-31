//go:build server

package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hawawa4/eirin/internal/gallery"
	"github.com/hawawa4/eirin/internal/indexer"
	"github.com/hawawa4/eirin/internal/store"
)

// publicPath is how the server's frontend names a library file in requests:
// by its opaque id. It publishes a gallery containing that one file.
func publicPath(a *App, real string) string {
	frame := store.Frame{NasPath: real, FrameType: store.FrameTypeImage, Public: true}
	if indexer.IsFitsFile(real) {
		frame.FrameType = store.FrameTypeProcessed
	}
	a.snapshots.gallery.state.Store(buildGallery(gallery.Default(), []store.Frame{frame}, nil, nil))
	return gallery.PublicPath(real)
}

// frame is a library frame the user marked public.
func frame(path, typ, object string) store.Frame {
	return store.Frame{NasPath: path, FrameType: typ, Object: object, Public: true}
}

func TestBuildGalleryShowsOnlyFinals(t *testing.T) {
	r := frame("/lib/m42.jpg", store.FrameTypeImage, "M 42")
	rejected := frame("/lib/bad.jpg", store.FrameTypeImage, "Bad")
	rejected.Rejected = true
	unmarked := frame("/lib/hidden.jpg", store.FrameTypeImage, "Hidden")
	unmarked.Public = false
	st := buildGallery(gallery.Default(), []store.Frame{
		r,
		rejected,
		unmarked,
		frame("/lib/light.fit", store.FrameTypeLight, "M 42"),
		frame("/lib/stack.fit", store.FrameTypeStacked, "M 42"),
		frame("/lib/final.fit", store.FrameTypeProcessed, "M 42"),
	}, nil, nil)
	// The FITS and the export are not twins by name: two pictures, one file each.
	if len(st.info.Images) != 2 || st.info.Images[0].Title != "M 42" || st.info.Images[1].Title != "M 42" {
		t.Fatalf("images = %+v, want the M 42 FITS and the M 42 export", st.info.Images)
	}
	if _, ok := st.index.Real(gallery.PublicPath("/lib/light.fit")); ok {
		t.Error("a light frame must not be reachable")
	}
	if _, ok := st.index.Real(gallery.PublicPath("/lib/bad.jpg")); ok {
		t.Error("a rejected image must not be reachable")
	}
	if _, ok := st.index.Real(gallery.PublicPath("/lib/hidden.jpg")); ok {
		t.Error("an image the user didn't mark public must not be reachable")
	}
}

func TestBuildGalleryNeverLeaksPaths(t *testing.T) {
	f := frame("/library/Secret Nebula/Stacked_30_Secret_10.0s_S50_20240101-221530.jpg", store.FrameTypeImage, "")
	st := buildGallery(gallery.Default(), []store.Frame{f}, nil, nil)
	data, err := json.Marshal(st.info)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"library", "Secret", "Stacked_30"} {
		if strings.Contains(string(data), leak) {
			t.Errorf("GalleryInfo leaks %q: %s", leak, data)
		}
	}
	img := st.info.Images[0]
	if img.Title != "Untitled" || img.Subs != 30 || img.Telescope != "S50" {
		t.Errorf("image = %+v, want an untitled S50 stack of 30", img)
	}
}

func TestBuildGalleryLinksAPicturesFiles(t *testing.T) {
	ra, scale := 10.0, 1.2
	fits := frame("/lib/M 47/final.fit", store.FrameTypeProcessed, "M 47")
	fits.RA, fits.PixelScale = &ra, &scale
	export := frame("/lib/M 47/final.png", store.FrameTypeImage, "M 47") // no WCS of its own
	renamed := frame("/lib/M 31/edit.jpg", store.FrameTypeImage, "M 31")
	m31 := frame("/lib/M 31/m31_final.fit", store.FrameTypeProcessed, "M 31")
	onlyFits := frame("/lib/M 42/m42_final.fit", store.FrameTypeProcessed, "M 42")
	onlyPNG := frame("/lib/Moon/moon.jpg", store.FrameTypeImage, "Moon")
	links := map[string]string{renamed.NasPath: m31.NasPath}
	st := buildGallery(gallery.Default(), []store.Frame{fits, export, renamed, m31, onlyFits, onlyPNG}, links, nil)

	if len(st.info.Images) != 4 {
		t.Fatalf("images = %+v, want 4 pictures", st.info.Images)
	}
	byTitle := map[string]GalleryImage{}
	for _, img := range st.info.Images {
		byTitle[img.Title] = img
	}
	id := gallery.PublicPath
	if g := byTitle["M 47"]; g.ImgPath != id(export.NasPath) || g.HQPath != id(fits.NasPath) {
		t.Errorf("M 47 (linked by name) = %+v, want both files", g)
	}
	if g := byTitle["M 31"]; g.ImgPath != id(renamed.NasPath) || g.HQPath != id(m31.NasPath) {
		t.Errorf("M 31 (linked by hand) = %+v, want both files", g)
	}
	if g := byTitle["M 42"]; g.ImgPath != "" || g.HQPath == "" {
		t.Errorf("M 42 = %+v, want only a high quality file", g)
	}
	if g := byTitle["Moon"]; g.ImgPath == "" || g.HQPath != "" {
		t.Errorf("Moon = %+v, want only an image", g)
	}
	// Every file of every picture is reachable; nothing else.
	for _, f := range []store.Frame{fits, export, renamed, m31, onlyFits, onlyPNG} {
		if _, ok := st.index.Real(id(f.NasPath)); !ok {
			t.Errorf("%s must be reachable", f.NasPath)
		}
	}
	// The picture is on the sky through its FITS's plate solution, once.
	if len(st.info.Sky) != 1 || st.info.Sky[0].Title != "M 47" {
		t.Errorf("sky = %+v, want the M 47 picture only", st.info.Sky)
	}
}

func TestPreviewRefusesRealPaths(t *testing.T) {
	a, path := newPreviewApp(t)
	publicPath(a, path)
	h := AssetMiddleware(a)(http.NotFoundHandler())
	for _, p := range []string{path, "/g/0000000000000000.png"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", rawPreviewURL(p, ""), nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", previewURL(a, path, ""), nil))
	if rec.Code != http.StatusOK {
		t.Errorf("by opaque id: status %d, want 200", rec.Code)
	}
}

func TestServerHasNoRawRoute(t *testing.T) {
	a := newTestApp(t)
	path := writeTestFITS(t, a, 64, 64)
	rec := httptest.NewRecorder()
	AssetMiddleware(a)(http.NotFoundHandler()).ServeHTTP(rec, httptest.NewRequest("GET", rawURL(path, ""), nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
}

func TestGalleryImageSizesByID(t *testing.T) {
	a, path := newPreviewApp(t)
	id := publicPath(a, path)
	g := NewGallery(a)
	got := g.GetImageSizes([]string{id, path, "/g/ffffffffffffffff.png"})
	if len(got) != 1 || got[id].Width != 1200 || got[id].Height != 400 {
		t.Errorf("GetImageSizes = %+v, want only %s at 1200×400", got, id)
	}
}

func TestGalleryBeforeFirstSnapshot(t *testing.T) {
	a := newTestApp(t)
	info := NewGallery(a).GetGallery()
	if info.Loaded || len(info.Images) != 0 {
		t.Errorf("GetGallery before a snapshot = %+v, want empty and not loaded", info)
	}
}

func TestGalleryUniverseHidesPaths(t *testing.T) {
	m31 := frame("/lib/secret/M31_final.png", store.FrameTypeImage, "M 31")
	m31.RA, m31.Dec = ptr(10.68), ptr(41.27)
	unnamed := frame("/lib/secret/untitled.png", store.FrameTypeImage, "")
	unnamed.RA, unnamed.Dec = ptr(120), ptr(-75)
	st := buildGallery(gallery.Default(), []store.Frame{m31, unnamed}, nil, map[string]float64{"cat:M31 Andromeda Galaxy": 2.5e6})
	if len(st.universe) != 2 {
		t.Fatalf("universe = %+v", st.universe)
	}
	b, _ := json.Marshal(st.universe)
	if strings.Contains(string(b), "/lib") || strings.Contains(string(b), "untitled") || strings.Contains(string(b), "M31_final") {
		t.Errorf("universe leaks a path or file name: %s", b)
	}
	if st.universe[0].DistanceLY != 2.5e6 || st.universe[0].Pictures[0].Path != gallery.PublicPath(m31.NasPath) {
		t.Errorf("M31 = %+v", st.universe[0])
	}
}
