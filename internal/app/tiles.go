package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/hawawa4/eirin/internal/previews"
)

// TilesRoute describes the tiles of a picture too large for PreviewRoute to
// show at full size (previews.TileInfo, as JSON), making them the first time.
//
//	GET /eirin/tiles?path=<nas path>&stretch=<0–3>
const TilesRoute = "/eirin/tiles"

// TileRoute serves one of those tiles as a JPEG. v is the version TilesRoute
// gave; when the picture has changed since, or its tiles were evicted, the
// answer is 410 and the viewer asks TilesRoute again.
//
//	GET /eirin/tile?path=<nas path>&stretch=<0–3>&v=<version>&z=<level>&x=<column>&y=<row>
const TileRoute = "/eirin/tile"

// tilesWait is how long a request waits for tiles being made before it is
// told to ask again: short enough for any proxy in front of the gallery.
const tilesWait = 10 * time.Second

func (a *App) serveTiles(w http.ResponseWriter, r *http.Request) {
	svc, req, ok := a.displayRequest(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), tilesWait)
	defer cancel()
	info, err := svc.Tiles(ctx, req)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		slog.Warn("tiles", "path", req.Path, "err", err)
		http.Error(w, "couldn't make the tiles", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(info)
}

func (a *App) serveTile(w http.ResponseWriter, r *http.Request) {
	svc, req, ok := a.displayRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var at [3]int
	for i, name := range []string{"z", "x", "y"} {
		n, err := strconv.Atoi(q.Get(name))
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		at[i] = n
	}
	data, err := svc.Tile(req, q.Get("v"), at[0], at[1], at[2])
	switch {
	case errors.Is(err, previews.ErrNoTile):
		http.Error(w, "no such tile", http.StatusGone)
		return
	case errors.Is(err, fs.ErrNotExist):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case err != nil:
		slog.Warn("tile", "path", req.Path, "err", err)
		http.Error(w, "couldn't read the tile", http.StatusInternalServerError)
		return
	}
	// The version is in the URL, so what it names never changes.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
