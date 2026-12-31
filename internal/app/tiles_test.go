package app

import (
	"encoding/json"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/hawawa4/eirin/internal/previews"
	"github.com/hawawa4/eirin/internal/store"
)

func getTiles(t *testing.T, h http.Handler, u string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", u, nil))
	return rec
}

func TestServeTiles(t *testing.T) {
	a := newTestApp(t)
	a.images.Store(previews.New(t.TempDir(), 1<<30))
	path := writeTestFITS(t, a, 8300, 600)
	must(t, a.store().UpsertFrame(path, store.Frame{FrameType: store.FrameTypeProcessed}))
	h := AssetMiddleware(a)(http.NotFoundHandler())
	q := "?path=" + url.QueryEscape(publicPath(a, path))

	rec := getTiles(t, h, TilesRoute+q)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var info previews.TileInfo
	must(t, json.Unmarshal(rec.Body.Bytes(), &info))
	if !info.Tiled || !info.Ready || info.Width != 8300 {
		t.Fatalf("info = %+v", info)
	}

	tile := TileRoute + q + "&v=" + info.Version
	rec = getTiles(t, h, tile+"&z=0&x=16&y=1")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("tile: status %d, %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	cfg, err := jpeg.DecodeConfig(rec.Body)
	must(t, err)
	if cfg.Width != 8300-16*512 || cfg.Height != 600-512 {
		t.Errorf("last tile is %d×%d", cfg.Width, cfg.Height)
	}

	for u, want := range map[string]int{
		tile + "&z=0&x=99&y=0":                 http.StatusGone,
		tile + "&z=0&x=0":                      http.StatusBadRequest,
		TileRoute + q + "&v=other&z=0&x=0&y=0": http.StatusGone,
		TilesRoute + "?path=relative.fit":      http.StatusBadRequest,
		TilesRoute + "?path=" + url.QueryEscape(filepath.Join(t.TempDir(), "missing.fit")): http.StatusNotFound,
	} {
		if rec := getTiles(t, h, u); rec.Code != want {
			t.Errorf("%s: status %d, want %d", u, rec.Code, want)
		}
	}
}

func TestServeTilesServerRefusesOutsideLibrary(t *testing.T) {
	if desktopModeEnabled {
		t.Skip("server builds only")
	}
	a := newTestApp(t)
	a.images.Store(previews.New(t.TempDir(), 1<<30))
	path := writeTestFITS(t, a, 8300, 60)
	h := AssetMiddleware(a)(http.NotFoundHandler())
	// The real path, which visitors never see, is refused by both routes.
	for _, route := range []string{TilesRoute, TileRoute} {
		u := fmt.Sprintf("%s?path=%s&v=x&z=0&x=0&y=0", route, url.QueryEscape(path))
		if rec := getTiles(t, h, u); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", route, rec.Code)
		}
	}
}
